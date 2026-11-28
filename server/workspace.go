package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxWorkspaceRead   = 2 << 20
	maxWorkspaceUpload = 512 << 20
)

var workspaceMounts = [...]string{"tasks", "sessions", "drafts"}

type wsLocation struct {
	root *os.Root
	name string
	rel  string
}

func workspaceMount(name string) string {
	for _, mount := range workspaceMounts {
		if name == mount || runtime.GOOS == "windows" && strings.EqualFold(name, mount) {
			return mount
		}
	}
	return ""
}

// Open a separate filesystem root for each artifact tree. A root over DataDir
// would still allow a link from a task into the database or another runtime tree.
func (s *Server) wsOpen(w http.ResponseWriter, rel string) (*wsLocation, bool) {
	if strings.ContainsAny(rel, "\\:\x00") {
		writeErr(w, 400, "非法路径")
		return nil, false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || runtime.GOOS == "windows" && part != "." && strings.TrimRight(part, " .") != part {
			writeErr(w, 400, "非法路径")
			return nil, false
		}
	}
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	name, mount := rel, "workspace"
	first, rest, _ := strings.Cut(rel, "/")
	if artifact := workspaceMount(first); artifact != "" {
		mount, name = artifact, rest
		rel = artifact
		if rest != "" {
			rel += "/" + rest
		}
	}
	if name == "" {
		name = "."
	}
	data, err := os.OpenRoot(s.m.dir)
	if err != nil {
		writeErr(w, 500, "无法打开工作空间")
		return nil, false
	}
	defer data.Close()
	if mount == "workspace" {
		if err := data.Mkdir(mount, 0o755); err != nil && !os.IsExist(err) {
			writeErr(w, 500, "无法创建工作空间")
			return nil, false
		}
	}
	root, err := data.OpenRoot(mount)
	if err != nil {
		writeErr(w, 404, "工作目录不存在或不可访问")
		return nil, false
	}
	// Compare the opened directory with a non-following lookup. This also closes
	// the link-swap gap between checking a mount and opening its handle.
	opened, openErr := root.Stat(".")
	entry, entryErr := data.Lstat(mount)
	if openErr != nil || entryErr != nil || !entry.IsDir() || entry.Mode()&os.ModeSymlink != 0 || !os.SameFile(opened, entry) {
		root.Close()
		writeErr(w, 400, "工作目录不能是链接")
		return nil, false
	}
	return &wsLocation{root: root, name: name, rel: rel}, true
}

type wsEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Dir       bool   `json:"dir"`
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	Protected bool   `json:"protected,omitempty"`
}

func (s *Server) wsList(w http.ResponseWriter, r *http.Request) {
	loc, ok := s.wsOpen(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer loc.root.Close()
	dir, err := loc.root.Open(loc.name)
	if err != nil {
		writeErr(w, 404, "路径不存在或不可访问")
		return
	}
	defer dir.Close()
	entries, err := dir.Readdir(-1)
	if err != nil {
		writeErr(w, 400, "无法读取目录")
		return
	}
	out := make([]wsEntry, 0, len(entries)+len(workspaceMounts))
	for _, info := range entries {
		if loc.rel == "" && workspaceMount(info.Name()) != "" {
			continue
		}
		out = append(out, wsEntry{Name: info.Name(), Path: path.Join(loc.rel, info.Name()), Dir: info.IsDir(), Size: info.Size(), MTime: info.ModTime().UnixMilli()})
	}
	if loc.rel == "" {
		data, err := os.OpenRoot(s.m.dir)
		if err != nil {
			writeErr(w, 500, "无法读取任务目录")
			return
		}
		defer data.Close()
		for _, mount := range workspaceMounts {
			info, err := data.Lstat(mount)
			if err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				out = append(out, wsEntry{Name: mount, Path: mount, Dir: true, MTime: info.ModTime().UnixMilli(), Protected: true})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, 200, map[string]any{"path": loc.rel, "entries": out})
}

func (s *Server) wsRead(w http.ResponseWriter, r *http.Request) {
	loc, ok := s.wsOpen(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer loc.root.Close()
	file, err := loc.root.Open(loc.name)
	if err != nil {
		writeErr(w, 404, "文件不存在或不可访问")
		return
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		writeErr(w, 400, "不是普通文件")
		return
	}
	if fi.Size() > maxWorkspaceRead {
		writeJSON(w, 200, map[string]any{"path": loc.rel, "size": fi.Size(), "too_large": true, "binary": true})
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxWorkspaceRead+1))
	if err != nil {
		writeErr(w, 500, "读取文件失败")
		return
	}
	if len(data) > maxWorkspaceRead {
		writeJSON(w, 200, map[string]any{"path": loc.rel, "size": len(data), "too_large": true, "binary": true})
		return
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		writeJSON(w, 200, map[string]any{"path": loc.rel, "size": fi.Size(), "binary": true})
		return
	}
	writeJSON(w, 200, map[string]any{"path": loc.rel, "size": fi.Size(), "binary": false, "content": string(data)})
}

func (s *Server) wsWrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	loc, ok := s.wsOpen(w, req.Path)
	if !ok {
		return
	}
	defer loc.root.Close()
	if loc.name == "." {
		writeErr(w, 400, "不能覆盖工作目录")
		return
	}
	if err := loc.root.MkdirAll(path.Dir(loc.name), 0o755); err != nil {
		writeErr(w, 400, "无法创建父目录")
		return
	}
	if err := loc.root.WriteFile(loc.name, []byte(req.Content), 0o644); err != nil {
		writeErr(w, 400, "无法写入文件")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": loc.rel})
}

func (s *Server) wsMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	loc, ok := s.wsOpen(w, req.Path)
	if !ok {
		return
	}
	defer loc.root.Close()
	if loc.name == "." {
		writeErr(w, 400, "不能替换工作目录")
		return
	}
	if err := loc.root.MkdirAll(loc.name, 0o755); err != nil {
		writeErr(w, 400, "无法创建目录")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": loc.rel})
}

func (s *Server) wsDelete(w http.ResponseWriter, r *http.Request) {
	loc, ok := s.wsOpen(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer loc.root.Close()
	if loc.name == "." {
		writeErr(w, 400, "不能删除工作目录")
		return
	}
	if _, err := loc.root.Stat(loc.name); err != nil {
		writeErr(w, 404, "路径不存在或不可访问")
		return
	}
	if err := loc.root.RemoveAll(loc.name); err != nil {
		writeErr(w, 400, "无法删除文件或目录")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) wsDownload(w http.ResponseWriter, r *http.Request) {
	loc, ok := s.wsOpen(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer loc.root.Close()
	file, err := loc.root.Open(loc.name)
	if err != nil {
		writeErr(w, 404, "文件不存在或不可访问")
		return
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		writeErr(w, 404, "不是普通文件")
		return
	}
	name := path.Base(loc.rel)
	w.Header().Set("Content-Disposition", "attachment; filename=\""+sanitizeFilename(name)+"\"; filename*=UTF-8''"+url.PathEscape(name))
	http.ServeContent(w, r, name, fi.ModTime(), file)
}

func (s *Server) wsUpload(w http.ResponseWriter, r *http.Request) {
	loc, ok := s.wsOpen(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer loc.root.Close()
	if fi, err := loc.root.Stat(loc.name); err != nil || !fi.IsDir() {
		writeErr(w, 400, "目标目录不存在或不可访问")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkspaceUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, 400, "解析上传失败或超出大小限制")
		return
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeErr(w, 400, "缺少上传文件(表单字段 file)")
		return
	}
	for _, hdr := range files {
		name := filepath.Base(hdr.Filename)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\:\x00") || strings.TrimRight(name, " .") != name || loc.rel == "" && workspaceMount(name) != "" {
			writeErr(w, 400, "非法文件名")
			return
		}
		if err := saveWorkspaceUpload(loc.root, hdr, path.Join(loc.name, name)); err != nil {
			writeErr(w, 400, "保存上传文件失败")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"uploaded": len(files)})
}

func saveWorkspaceUpload(root *os.Root, hdr *multipart.FileHeader, dest string) error {
	src, err := hdr.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := root.Create(dest)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, src)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

func saveUpload(hdr *multipart.FileHeader, dest string) error {
	src, err := hdr.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, src)
	return err
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\"", "")
	name = strings.ReplaceAll(name, "\\", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "\r", "")
	return name
}
