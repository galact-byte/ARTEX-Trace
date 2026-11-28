package traffic

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// Keep an offline import within the same total byte budget as client evidence.
const MaxCaptureImportBytes = 32 << 20

var (
	ErrInvalidCapture  = errors.New("抓包文件无效")
	ErrCaptureTooLarge = errors.New("抓包文件超过32 MiB")
)

type CaptureImportResult struct {
	SourceSHA256 string   `json:"source_sha256"`
	Records      int      `json:"records"`
	Imported     int      `json:"imported"`
	Existing     int      `json:"existing"`
	Incomplete   int      `json:"incomplete"`
	TrafficIDs   []string `json:"traffic_ids"`
}

// CaptureSource is a claim about the supplied file, not proof of client identity.
type CaptureSource struct {
	SHA256         string `json:"sha256"`
	Record         int    `json:"record"`
	CapturedAtMS   int64  `json:"captured_at_ms"`
	RequestSHA256  string `json:"request_sha256"`
	ResponseSHA256 string `json:"response_sha256"`
	ImportedAt     string `json:"imported_at"`
}

type captureEvent struct {
	TimeMS   int64  `json:"time_ms"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      *bool  `json:"tls"`
	Request  []byte `json:"request"`
	Response []byte `json:"response"`
}

type capturedExchange struct {
	event                 captureEvent
	record                int
	request               *http.Request
	response              *http.Response
	url                   *url.URL
	reqHead, respHead     string
	reqBody, respBody     []byte
	id                    string
	reqStored, respStored storedBody
}

func captureSHA(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func captureHTTP(raw []byte) (string, []byte, error) {
	head, body, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok {
		return "", nil, errors.New("缺少完整HTTP头")
	}
	return string(head), body, nil
}

func captureAuthority(u *url.URL) string {
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func parseCaptureEvent(e captureEvent, record int) (capturedExchange, error) {
	x := capturedExchange{event: e, record: record}
	if e.TimeMS <= 0 || e.TimeMS > 253402300799999 || e.TLS == nil || e.Port < 1 || e.Port > 65535 || e.Host == "" || strings.ContainsAny(e.Host, "/?#@\\ \t\r\n") || (strings.Contains(e.Host, ":") && net.ParseIP(e.Host) == nil) {
		return x, errors.New("time_ms、host、port或tls无效")
	}
	var err error
	x.reqHead, x.reqBody, err = captureHTTP(e.Request)
	if err != nil {
		return x, fmt.Errorf("请求: %w", err)
	}
	rr := bufio.NewReader(bytes.NewReader(e.Request))
	x.request, err = http.ReadRequest(rr)
	if err != nil {
		return x, fmt.Errorf("请求: %w", err)
	}
	if _, err := io.Copy(io.Discard, x.request.Body); err != nil {
		return x, fmt.Errorf("请求正文不完整: %w", err)
	}
	if _, err := rr.Peek(1); !errors.Is(err, io.EOF) {
		return x, errors.New("请求正文超出声明长度")
	}
	scheme := "http"
	if *e.TLS {
		scheme = "https"
	}
	origin := &url.URL{Scheme: scheme, Host: net.JoinHostPort(e.Host, strconv.Itoa(e.Port))}
	hostURL, err := url.Parse(scheme + "://" + x.request.Host)
	if err != nil || hostURL.User != nil || hostURL.Path != "" || hostURL.RawQuery != "" || hostURL.Fragment != "" || captureAuthority(hostURL) != captureAuthority(origin) {
		return x, errors.New("请求Host与抓包目标不一致")
	}
	x.url = x.request.URL
	if x.url.IsAbs() {
		if x.url.User != nil || x.url.Scheme != scheme || captureAuthority(x.url) != captureAuthority(origin) {
			return x, errors.New("请求URL与抓包目标不一致")
		}
	} else {
		if !strings.HasPrefix(x.request.RequestURI, "/") || x.url.Host != "" {
			return x, errors.New("不支持该请求目标")
		}
		u := *x.url
		u.Scheme, u.Host = scheme, origin.Host
		if (scheme == "https" && e.Port == 443) || (scheme == "http" && e.Port == 80) {
			u.Host = e.Host
			if strings.Contains(e.Host, ":") {
				u.Host = "[" + e.Host + "]"
			}
		}
		x.url = &u
	}
	if e.Response == nil {
		return x, nil
	}
	x.respHead, x.respBody, err = captureHTTP(e.Response)
	if err != nil {
		return x, fmt.Errorf("响应: %w", err)
	}
	br := bufio.NewReader(bytes.NewReader(e.Response))
	x.response, err = http.ReadResponse(br, x.request)
	if err != nil {
		return x, fmt.Errorf("响应: %w", err)
	}
	if x.response.StatusCode < 200 || x.response.StatusCode > 599 {
		return x, errors.New("不是完整的最终HTTP响应")
	}
	if _, err := io.Copy(io.Discard, x.response.Body); err != nil {
		return x, fmt.Errorf("响应正文不完整: %w", err)
	}
	if _, err := br.Peek(1); !errors.Is(err, io.EOF) {
		return x, errors.New("响应正文超出声明长度")
	}
	return x, nil
}

// ImportCapture imports completed scoped-capture NDJSON events without replaying
// requests. Validation precedes all writes; one transaction commits the batch.
func (t *Traffic) ImportCapture(ctx context.Context, r io.Reader) (out CaptureImportResult, err error) {
	if err := ctx.Err(); err != nil {
		return out, err
	}
	input, err := io.ReadAll(io.LimitReader(r, MaxCaptureImportBytes+1))
	if err != nil {
		return out, fmt.Errorf("读取抓包: %w", err)
	}
	if len(input) > MaxCaptureImportBytes {
		return out, ErrCaptureTooLarge
	}
	out.SourceSHA256 = captureSHA(input)
	out.TrafficIDs = []string{}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	var exchanges []capturedExchange
	for {
		if err := ctx.Err(); err != nil {
			return CaptureImportResult{}, err
		}
		var event captureEvent
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return CaptureImportResult{}, fmt.Errorf("%w: 第%d个事件: %v", ErrInvalidCapture, out.Records+1, err)
		}
		out.Records++
		x, err := parseCaptureEvent(event, out.Records)
		if err != nil {
			return CaptureImportResult{}, fmt.Errorf("%w: 第%d个事件: %v", ErrInvalidCapture, out.Records, err)
		}
		if event.Response == nil {
			out.Incomplete++
			continue
		}
		x.id = fmt.Sprintf("import-%s-%06d", out.SourceSHA256, out.Records)
		exchanges = append(exchanges, x)
		out.TrafficIDs = append(out.TrafficIDs, x.id)
	}
	if len(exchanges) == 0 {
		return CaptureImportResult{}, fmt.Errorf("%w: 没有完整请求响应；仅请求事件不能作为成功抓包", ErrInvalidCapture)
	}

	t.wmu.Lock()
	defer t.wmu.Unlock()
	if t.stopping() {
		return CaptureImportResult{}, errors.New("流量存储已关闭")
	}
	var createdBlobs []string
	committed := false
	defer func() {
		if !committed {
			for _, path := range createdBlobs {
				_ = os.Remove(path)
			}
		}
	}()
	var pending []capturedExchange
	for _, x := range exchanges {
		var exists int
		if err := t.db.QueryRowContext(ctx, `SELECT count(*) FROM exchanges WHERE id=?`, x.id).Scan(&exists); err != nil {
			return CaptureImportResult{}, err
		}
		if exists != 0 {
			out.Existing++
			continue
		}
		x.reqStored, err = t.spillCapture(x.reqBody, x.request.Header.Get("Content-Type"), &createdBlobs)
		if err != nil {
			return CaptureImportResult{}, err
		}
		x.respStored, err = t.spillCapture(x.respBody, x.response.Header.Get("Content-Type"), &createdBlobs)
		if err != nil {
			return CaptureImportResult{}, err
		}
		pending = append(pending, x)
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return CaptureImportResult{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	importedAt := time.Now().UTC().Format(time.RFC3339Nano)
	for _, x := range pending {
		if err := t.insertCapture(ctx, tx, x, out.SourceSHA256, importedAt); err != nil {
			return CaptureImportResult{}, err
		}
		out.Imported++
	}
	if err := tx.Commit(); err != nil {
		return CaptureImportResult{}, err
	}
	committed = true
	return out, nil
}

// The recorder may degrade to a preview on disk failure; imported evidence must
// instead fail atomically, because a preview must never masquerade as raw bytes.
func (t *Traffic) spillCapture(body []byte, ct string, created *[]string) (storedBody, error) {
	if len(body) > maxInlineBody {
		h := captureSHA(body)
		p := filepath.Join(t.dir, "_blobs", "sha256", h[:2], h+".bin")
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			*created = append(*created, p)
		}
	}
	sb := t.spill(body, ct)
	if len(body) <= maxInlineBody {
		return sb, nil
	}
	if sb.hash == "" {
		return storedBody{}, errors.New("保存抓包正文失败，未导入任何记录")
	}
	f, size, err := t.Blob(sb.hash)
	if err != nil {
		return storedBody{}, fmt.Errorf("读取抓包正文: %w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, int64(len(body))+1))
	closeErr := f.Close()
	if size != int64(len(body)) || readErr != nil || closeErr != nil || !bytes.Equal(raw, body) {
		return storedBody{}, errors.New("抓包正文持久化校验失败，未导入任何记录")
	}
	return sb, nil
}

func (t *Traffic) insertCapture(ctx context.Context, tx *sql.Tx, x capturedExchange, sourceSHA, importedAt string) error {
	rb, pb := x.reqStored, x.respStored
	res, err := tx.ExecContext(ctx, `INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path) VALUES(?,?,?,?,?,?,?,?,?,?,'')`,
		x.id, x.event.TimeMS/1000, x.event.Host, x.request.Method, db.TemplatePath(x.url.EscapedPath()), x.url.String(), x.response.StatusCode, x.response.Header.Get("Content-Type"), len(x.reqBody), len(x.respBody))
	if err != nil {
		return err
	}
	rowid, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO exchange_bodies(id,req_head,req_body,req_blob,resp_head,resp_body,resp_blob) VALUES(?,?,?,?,?,?,?)`, x.id, x.reqHead, rb.inline, nullIfEmpty(rb.hash), x.respHead, pb.inline, nullIfEmpty(pb.hash)); err != nil {
		return err
	}
	for _, h := range []string{rb.hash, pb.hash} {
		if h != "" {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO blob_refs(hash,exchange_id) VALUES(?,?)`, h, x.id); err != nil {
				return err
			}
		}
	}
	if t.fts {
		text := strings.Join([]string{x.url.String(), x.reqHead, rb.index, x.respHead, pb.index}, "\n")
		if _, err := tx.ExecContext(ctx, `INSERT INTO ex_fts(rowid,content) VALUES(?,?)`, rowid, text); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO capture_sources(exchange_id,source_sha256,record_number,captured_at_ms,request_sha256,response_sha256,imported_at) VALUES(?,?,?,?,?,?,?)`, x.id, sourceSHA, x.record, x.event.TimeMS, captureSHA(x.event.Request), captureSHA(x.event.Response), importedAt)
	return err
}

func (t *Traffic) CaptureSource(id string) (*CaptureSource, error) {
	var source CaptureSource
	err := t.db.QueryRow(`SELECT source_sha256,record_number,captured_at_ms,request_sha256,response_sha256,imported_at FROM capture_sources WHERE exchange_id=?`, id).Scan(&source.SHA256, &source.Record, &source.CapturedAtMS, &source.RequestSHA256, &source.ResponseSHA256, &source.ImportedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &source, nil
}
