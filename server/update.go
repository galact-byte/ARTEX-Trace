package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"sync"
	"time"

	"github.com/Autumn-27/artex/selfupdate"
)

// Downloads are separate from restart admission: a running task never grants
// permission to stop the backend merely because staging finished.

// restartCh 在升级就绪或回滚完成后关闭，main 收到后以 ExitRestart 退出。
var (
	restartOnce sync.Once
	restartCh   = make(chan struct{})
)

// RestartRequested 返回一个在"请退出并让守护进程重新拉起我"时关闭的 channel。
func RestartRequested() <-chan struct{} { return restartCh }

func requestRestart() { restartOnce.Do(func() { close(restartCh) }) }

// bootState 是本次启动时 selfupdate.Bootstrap 的结论（升级成功 / 刚回滚 /
// 暂存件被丢弃），由 main 注入，供 /api/update/check 如实告诉前端上一次升级的下场。
var (
	bootStateMu sync.Mutex
	bootState   selfupdate.State
)

// SetBootUpdateState 由 main 在启动时调用一次。
func SetBootUpdateState(st selfupdate.State) {
	bootStateMu.Lock()
	defer bootStateMu.Unlock()
	bootState = st
	if st.StagedVersion != "" {
		updHub.mu.Lock()
		updHub.cur = updateProgress{Phase: selfupdate.PhaseStaged, Percent: 100, Version: st.StagedVersion, Message: st.Detail}
		updHub.mu.Unlock()
	}
}

func bootUpdateState() selfupdate.State {
	bootStateMu.Lock()
	defer bootStateMu.Unlock()
	return bootState
}

// releaseCache 缓存 GitHub 的最新版本查询结果。
//
// 顶栏的"有新版本"提示会在每次整页加载时查一次，而未认证的 GitHub API 是
// 每 IP 每小时 60 次——不缓存的话，多开几个标签页或刷几次页面就把配额耗光了，
// 之后真想更新时反而查不动。用户显式点"检查更新"时可以 force 绕过缓存。
type releaseCache struct {
	mu  sync.Mutex
	rel *selfupdate.Release
	err error
	at  time.Time
	// fetch 是取数函数，仅为测试留的注入点；为 nil 时走真正的 GitHub 查询。
	fetch func(context.Context, *http.Client) (*selfupdate.Release, error)
}

const (
	releaseTTL = 30 * time.Minute
	// 失败结果也缓存一小会儿，否则 GitHub 不可达时每次页面加载都要干等一次超时；
	// 但 TTL 要短，网络恢复后很快就能自己好。
	releaseErrTTL = 2 * time.Minute
	// 查询用的超时。NewClient 的 30 分钟超时是给下载整包用的，查版本不能等那么久。
	releaseTimeout = 20 * time.Second
)

var relCache = &releaseCache{}

// get 返回最新 Release，命中缓存则不访问网络。
//
// 取数期间一直持有锁：并发请求会排队等同一次查询的结果，而不是各自去打 GitHub
// （页面刚加载时多个标签页同时来查，正是最容易触发限流的时刻）。
func (c *releaseCache) get(ctx context.Context, client *http.Client, force bool) (*selfupdate.Release, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !force {
		ttl := releaseTTL
		if c.err != nil {
			ttl = releaseErrTTL
		}
		if !c.at.IsZero() && time.Since(c.at) < ttl {
			return c.rel, c.err
		}
	}

	fetch := c.fetch
	if fetch == nil {
		fetch = selfupdate.FetchLatest
	}
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	rel, err := fetch(ctx, client)
	if err == nil && rel == nil {
		err = fmt.Errorf("发行服务返回了空版本")
	}
	// 请求被取消（用户关了标签页）不代表 GitHub 有问题，别把它写进缓存，
	// 否则下一个访客会拿到一条莫名其妙的"已取消"错误。
	if err != nil && ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
		return c.rel, err
	}
	c.rel, c.err, c.at = rel, err, time.Now()
	return rel, err
}

// updateProgress 是推给前端的一条进度。
type updateProgress struct {
	Phase   selfupdate.Phase `json:"phase"`
	Percent int              `json:"percent"` // 仅下载阶段有意义；其余为 -1
	Message string           `json:"message"`
	Version string           `json:"version,omitempty"`
	Error   string           `json:"error,omitempty"`
}

// updateHub 持有一次升级的进度并广播给 SSE 订阅者。
//
// running 同时充当互斥：升级期间再次 POST /api/update/apply 直接 409，
// 避免两个 goroutine 同时往同一个 artex.new 写。
type updateHub struct {
	mu      sync.Mutex
	running bool
	cur     updateProgress
	subs    map[chan updateProgress]struct{}
}

var updHub = &updateHub{
	cur:  updateProgress{Phase: selfupdate.PhaseIdle, Percent: -1},
	subs: map[chan updateProgress]struct{}{},
}

// begin 抢占升级权限，已在进行中则返回 false。
func (h *updateHub) begin(version string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running || h.cur.Phase == selfupdate.PhaseStaged {
		return false
	}
	h.running = true
	h.cur = updateProgress{Phase: selfupdate.PhaseDownload, Percent: 0, Message: "准备中…", Version: version}
	h.fanout(h.cur)
	return true
}

// finish 结束一次升级。err 为 nil 表示暂存成功，等待重启。
func (h *updateHub) finish(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running = false
	if err != nil {
		h.cur = updateProgress{Phase: selfupdate.PhaseFailed, Percent: -1, Message: "更新失败", Error: err.Error(), Version: h.cur.Version}
	} else {
		h.cur = updateProgress{Phase: selfupdate.PhaseStaged, Percent: 100, Message: "新版已下载，空闲后可确认重启更新", Version: h.cur.Version}
	}
	h.fanout(h.cur)
}

func (h *updateHub) publish(ph selfupdate.Phase, pct int, msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cur = updateProgress{Phase: ph, Percent: pct, Message: msg, Version: h.cur.Version}
	h.fanout(h.cur)
}

// fanout 必须在持有 h.mu 时调用。订阅者 channel 是有缓冲的，满了就丢——
// 进度是可丢弃的瞬时信息，绝不能让一个卡住的 SSE 连接阻塞升级本身。
func (h *updateHub) fanout(p updateProgress) {
	for ch := range h.subs {
		select {
		case ch <- p:
		default:
		}
	}
}

func (h *updateHub) snapshot() (updateProgress, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur, h.running
}

func (h *updateHub) subscribe() (<-chan updateProgress, func()) {
	ch := make(chan updateProgress, 64)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			h.mu.Unlock()
			close(ch)
		})
	}
}

// updateCheck 只查询发行元数据，不下载、暂存或替换程序文件。
// Web 端按服务端主机而非浏览器设备选择发行包。
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	current := BuildVersion
	mode := "binary"
	if selfupdate.InDocker() {
		mode = "docker"
	}
	delivery := "web"
	if s.desktopSession != nil {
		delivery = "desktop"
	}
	boot := bootUpdateState()
	out := map[string]any{
		"delivery":        delivery,
		"html_url":        "https://github.com/" + selfupdate.Repo + "/releases",
		"has_update":      false,
		"asset_available": false,
		"updatable":       false,
		"apply_supported": false,
		"current":         current,
		"mode":            mode,
		"os":              runtime.GOOS,
		"arch":            runtime.GOARCH,
		"has_backup":      selfupdate.HasBackup(),
		"repo":            selfupdate.Repo,
		"boot_notice":     boot.Detail,
		"rolled_back":     boot.RolledBack,
	}
	cur, running := updHub.snapshot()
	out["progress"] = cur
	out["updating"] = running

	// 顶栏提示走缓存（默认）；用户点"检查更新"时带 force=1 强制回源。
	force := r.URL.Query().Get("force") != ""
	client := selfupdate.NewClient(s.m.GlobalProxy())
	rel, err := relCache.get(r.Context(), client, force)
	if err != nil {
		out["error"] = err.Error()
		writeJSON(w, 200, out)
		return
	}

	latest := rel.TagName
	out["latest"] = latest
	out["notes"] = rel.Body
	out["html_url"] = "https://github.com/" + selfupdate.Repo + "/releases/tag/" + url.PathEscape(latest)
	if !rel.PublishedAt.IsZero() {
		out["published_at"] = rel.PublishedAt.Format(time.RFC3339)
	}

	if asset, ok := selfupdate.ReleaseDownload(rel, delivery, runtime.GOOS, runtime.GOARCH); ok {
		out["asset"] = asset.Name
		out["asset_available"] = true
		out["download_url"] = asset.URL
		out["size"] = asset.Size
	}

	cmp, comparable := selfupdate.CompareVersions(current, latest)
	out["comparable"] = comparable
	out["has_update"] = comparable && cmp < 0
	supported := mode != "docker" && (delivery == "web" || runtime.GOOS == "windows")
	modern, known := selfupdate.CompareVersions(latest, "v0.5.3")
	supported = supported && known && modern >= 0
	out["apply_supported"] = supported
	out["updatable"] = supported && comparable && cmp < 0 && out["asset_available"] == true
	if supported {
		out["reason"] = "下载并校验后，空闲时确认重启；不迁移或覆盖用户数据"
	} else if mode == "docker" {
		out["reason"] = "Docker 通过更新镜像升级，不在容器内替换程序"
	} else {
		out["reason"] = "此版本或平台需要使用发行包安装升级"
	}
	if !comparable {
		out["reason"] = fmt.Sprintf("当前为开发构建 %q，无法自动比较版本；可查看最新正式版。", current)
	}
	writeJSON(w, 200, out)
}

// updateApply accepts only the latest public release, never client-supplied URLs.
func (s *Server) updateApply(w http.ResponseWriter, r *http.Request) {
	client := selfupdate.NewClient(s.m.GlobalProxy())
	rel, err := relCache.get(r.Context(), client, false)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	cmp, ok := selfupdate.CompareVersions(BuildVersion, rel.TagName)
	if !ok {
		writeErr(w, http.StatusBadRequest, "开发构建不能自动覆盖，请使用正式安装包")
		return
	}
	if cmp >= 0 {
		writeErr(w, http.StatusConflict, "当前版本不低于最新正式版，无需更新")
		return
	}
	delivery := "web"
	if s.desktopSession != nil {
		delivery = "desktop"
	}
	if selfupdate.InDocker() || (delivery == "desktop" && runtime.GOOS != "windows") {
		writeErr(w, http.StatusConflict, "当前部署需要通过镜像或系统安装器升级")
		return
	}
	if s.updateStopping.Load() {
		writeErr(w, http.StatusConflict, "正在准备重启")
		return
	}
	if _, ok := selfupdate.ReleaseDownload(rel, delivery, runtime.GOOS, runtime.GOARCH); !ok {
		writeErr(w, http.StatusConflict, "最新发行版缺少本平台完整发布包")
		return
	}
	if !updHub.begin(rel.TagName) {
		writeErr(w, http.StatusConflict, "更新已在下载或已准备好，请勿重复操作")
		return
	}
	started := s.startBackground(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Minute)
		defer cancel()
		err := selfupdate.StageDelivery(ctx, client, rel, BuildVersion, delivery, updHub.publish)
		updHub.finish(err)
	})
	if !started {
		updHub.finish(fmt.Errorf("服务正在关闭"))
		writeErr(w, http.StatusServiceUnavailable, "服务正在关闭")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "target": rel.TagName})
}

// updateRollback 不再替换文件，回退由用户使用独立备份完成。
func (s *Server) updateRollback(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusGone, "内置回滚已停用，请关闭程序并使用升级前的独立备份恢复")
}

// updateStream 以 SSE 推送更新进度。
func (s *Server) updateStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := updHub.subscribe()
	defer unsub()

	send := func(p updateProgress) {
		b, _ := json.Marshal(p)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	// 先补一条当前状态，页面刷新后能立刻看到进行中的升级。
	cur, _ := updHub.snapshot()
	send(cur)

	ctx := r.Context()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case p, ok := <-ch:
			if !ok {
				return
			}
			send(p)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
