package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func workspaceFixture(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{
		"portable-postgres/data/PG_VERSION", "traffic/recording", "webview/profile",
		"logs/current.log", "desktop.json", "future-runtime/private.key",
		"transcripts/exp12-main.jsonl", "archives/tasks/77.zip", "legacy-upload.txt",
		"workspace/notes.txt", "tasks/77/report.txt", "sessions/chat-1/report.txt", "drafts/draft-1/input.txt",
	} {
		workspacePut(t, dir, name, "original:"+name)
	}
	return &Server{m: &Manager{dir: dir}}, dir
}

func workspacePut(t *testing.T, dir, name, content string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func workspaceRequest(t *testing.T, s *Server, operation, name string) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	method := http.MethodGet
	contentType := "application/json"
	if operation == "write" || operation == "mkdir" {
		method = http.MethodPost
		data, err := json.Marshal(map[string]string{"path": name, "content": "updated"})
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(data)
	} else if operation == "delete" {
		method = http.MethodDelete
	} else if operation == "upload" {
		method = http.MethodPost
		var data bytes.Buffer
		writer := multipart.NewWriter(&data)
		part, err := writer.CreateFormFile("file", "uploaded.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, "uploaded"); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		contentType = writer.FormDataContentType()
		body = &data
	}
	r := httptest.NewRequest(method, "/api/workspace/"+operation+"?path="+url.QueryEscape(name), body)
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	handlers := map[string]http.HandlerFunc{
		"list": s.wsList, "read": s.wsRead, "download": s.wsDownload,
		"write": s.wsWrite, "mkdir": s.wsMkdir, "delete": s.wsDelete, "upload": s.wsUpload,
	}
	handlers[operation](w, r)
	return w
}

func workspaceAssertContent(t *testing.T, dir, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil || string(data) != want {
		t.Fatalf("%s: content=%q error=%v; want %q", name, data, err, want)
	}
}

func TestWorkspaceRootExposesOnlyUserFilesAndArtifactMounts(t *testing.T) {
	s, dir := workspaceFixture(t)
	w := workspaceRequest(t, s, "list", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var result struct {
		Path    string `json:"path"`
		Entries []struct {
			Path      string `json:"path"`
			Protected bool   `json:"protected"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range result.Entries {
		paths = append(paths, entry.Path)
		if entry.Path != "notes.txt" && !entry.Protected {
			t.Errorf("artifact root must not offer recursive deletion: %+v", entry)
		}
	}
	sort.Strings(paths)
	if want := []string{"drafts", "notes.txt", "sessions", "tasks"}; result.Path != "" || !reflect.DeepEqual(paths, want) {
		t.Fatalf("root path=%q entries=%v; want only %v", result.Path, paths, want)
	}
	// No migration or destructive cleanup is allowed merely by opening the page.
	workspaceAssertContent(t, dir, "legacy-upload.txt", "original:legacy-upload.txt")
	workspaceAssertContent(t, dir, "portable-postgres/data/PG_VERSION", "original:portable-postgres/data/PG_VERSION")
}

func TestWorkspaceRuntimePathsAreNotExposedOrModified(t *testing.T) {
	for _, name := range []string{"desktop.json", "logs/current.log", "traffic/recording", "portable-postgres/data/PG_VERSION", "future-runtime/private.key", "transcripts/exp12-main.jsonl", "archives/tasks/77.zip"} {
		for _, operation := range []string{"read", "download", "delete", "write"} {
			t.Run(operation+"/"+name, func(t *testing.T) {
				s, dir := workspaceFixture(t)
				w := workspaceRequest(t, s, operation, name)
				if operation == "write" {
					if w.Code != http.StatusOK {
						t.Fatalf("ordinary user file with same name: %d %s", w.Code, w.Body)
					}
					workspaceAssertContent(t, dir, "workspace/"+name, "updated")
				} else if w.Code >= 200 && w.Code < 300 {
					t.Errorf("runtime data exposed through %s: %d %s", operation, w.Code, w.Body)
				}
				workspaceAssertContent(t, dir, name, "original:"+name)
			})
		}
	}
}

func TestWorkspaceUserCRUDAndUploadStayInDedicatedDirectory(t *testing.T) {
	s, dir := workspaceFixture(t)
	for _, step := range []struct{ op, path string }{
		{"mkdir", "材料"}, {"write", "材料/说明.txt"}, {"upload", "材料"},
	} {
		w := workspaceRequest(t, s, step.op, step.path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", step.op, step.path, w.Code, w.Body)
		}
	}
	workspaceAssertContent(t, dir, "workspace/材料/说明.txt", "updated")
	workspaceAssertContent(t, dir, "workspace/材料/uploaded.txt", "uploaded")
	for _, operation := range []string{"read", "download"} {
		w := workspaceRequest(t, s, operation, "材料/说明.txt")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "updated") {
			t.Fatalf("%s: %d %s", operation, w.Code, w.Body)
		}
	}
	w := workspaceRequest(t, s, "delete", "材料")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace", "材料")); !os.IsNotExist(err) {
		t.Fatalf("user directory was not deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "材料")); !os.IsNotExist(err) {
		t.Fatalf("workspace operation created a legacy data-root file: %v", err)
	}
	workspaceAssertContent(t, dir, "desktop.json", "original:desktop.json")
}

func TestWorkspaceExistingTaskAndChatPathsRemainUsable(t *testing.T) {
	s, dir := workspaceFixture(t)
	for _, name := range []string{"tasks/77/report.txt", "sessions/chat-1/report.txt", "drafts/draft-1/input.txt"} {
		w := workspaceRequest(t, s, "download", name)
		if w.Code != http.StatusOK || w.Body.String() != "original:"+name {
			t.Fatalf("legacy artifact %s: %d %s", name, w.Code, w.Body)
		}
		w = workspaceRequest(t, s, "write", name)
		if w.Code != http.StatusOK {
			t.Fatalf("edit artifact: %d %s", w.Code, w.Body)
		}
		workspaceAssertContent(t, dir, name, "updated")
	}
	for _, root := range []string{"", "/", "tasks", "sessions", "drafts"} {
		w := workspaceRequest(t, s, "delete", root)
		if w.Code != http.StatusBadRequest {
			t.Errorf("deletion of root %q: %d; want 400", root, w.Code)
		}
	}
	workspaceAssertContent(t, dir, "tasks/77/report.txt", "updated")
}

func TestWorkspaceRejectsTraversalInsteadOfNormalizingItToAnotherFile(t *testing.T) {
	for _, name := range []string{"../desktop.json", "a/../../desktop.json", `..\desktop.json`, `tasks\..\desktop.json`, "/../desktop.json", "tasks/77/../../../desktop.json", "C:/Windows/system.ini"} {
		for _, op := range []string{"list", "read", "download", "write", "mkdir", "delete", "upload"} {
			t.Run(op+"/"+name, func(t *testing.T) {
				s, dir := workspaceFixture(t)
				w := workspaceRequest(t, s, op, name)
				if w.Code != http.StatusBadRequest {
					t.Errorf("invalid path: %d %s; want 400", w.Code, w.Body)
				}
				workspaceAssertContent(t, dir, "desktop.json", "original:desktop.json")
			})
		}
	}
}

func TestWorkspaceSymlinksCannotReachRuntimeOrOtherArtifactTrees(t *testing.T) {
	for _, link := range []string{"workspace/leak", "tasks/77/leak", "sessions/chat-1/leak"} {
		for _, op := range []string{"list", "read", "download", "write", "mkdir", "delete", "upload"} {
			t.Run(op+"/"+link, func(t *testing.T) {
				s, dir := workspaceFixture(t)
				target := filepath.Join(dir, "portable-postgres", "data")
				workspaceDirectoryLink(t, target, filepath.Join(dir, filepath.FromSlash(link)))
				name := strings.TrimPrefix(link, "workspace/")
				if op != "list" && op != "upload" {
					name += "/PG_VERSION"
				}
				w := workspaceRequest(t, s, op, name)
				if w.Code >= 200 && w.Code < 300 {
					t.Errorf("symlink escape accepted: %d %s", w.Code, w.Body)
				}
				workspaceAssertContent(t, dir, "portable-postgres/data/PG_VERSION", "original:portable-postgres/data/PG_VERSION")
				if _, err := os.Stat(filepath.Join(target, "uploaded.txt")); !os.IsNotExist(err) {
					t.Errorf("upload escaped into runtime data: %v", err)
				}
			})
		}
	}
}

func workspaceDirectoryLink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("create Windows junction: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceLinkedRootCannotAliasRuntimeDirectory(t *testing.T) {
	for _, mount := range []string{"workspace", "tasks", "sessions", "drafts"} {
		t.Run(mount, func(t *testing.T) {
			dir := t.TempDir()
			workspacePut(t, dir, "portable-postgres/data/PG_VERSION", "keep")
			workspaceDirectoryLink(t, filepath.Join(dir, "portable-postgres", "data"), filepath.Join(dir, mount))
			s := &Server{m: &Manager{dir: dir}}
			name := "PG_VERSION"
			if mount != "workspace" {
				name = mount + "/PG_VERSION"
			}
			for _, op := range []string{"read", "download", "write", "delete"} {
				w := workspaceRequest(t, s, op, name)
				if w.Code >= 200 && w.Code < 300 {
					t.Errorf("%s followed linked mount: %d %s", op, w.Code, w.Body)
				}
			}
			workspaceAssertContent(t, dir, "portable-postgres/data/PG_VERSION", "keep")
		})
	}
}

func TestWorkspaceMissingDedicatedDirectoryIsInitializedWithoutMovingRuntime(t *testing.T) {
	dir := t.TempDir()
	workspacePut(t, dir, "desktop.json", "keep")
	s := &Server{m: &Manager{dir: dir}}
	w := workspaceRequest(t, s, "list", "")
	if w.Code != http.StatusOK {
		t.Fatalf("first open: %d %s", w.Code, w.Body)
	}
	fi, err := os.Stat(filepath.Join(dir, "workspace"))
	if err != nil || !fi.IsDir() {
		t.Fatalf("dedicated workspace not initialized: %v", err)
	}
	workspaceAssertContent(t, dir, "desktop.json", "keep")
}
