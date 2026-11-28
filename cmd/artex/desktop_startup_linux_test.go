//go:build desktop && linux

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func TestDesktopBackendWaitsForLoadingDocumentAndStartsOnce(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("requires the isolated native startup-check display")
	}
	var loadingReady, tasksReady, startedEarly atomic.Bool
	var starts atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/loading-ready.svg", func(w http.ResponseWriter, _ *http.Request) {
		loadingReady.Store(true)
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
	})
	mux.HandleFunc("/tasks-ready.svg", func(w http.ResponseWriter, _ *http.Request) {
		tasksReady.Store(true)
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
	})
	mux.HandleFunc("/tasks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Task page</title><h1>Tasks</h1><img src="/tasks-ready.svg" alt="">`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	app := application.New(application.Options{
		Name:  "ARTEX startup regression",
		Linux: application.LinuxOptions{ApplicationID: "io.github.galactbyte.artextrace.startupcheck"},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ARTEX startup regression", Width: 800, Height: 600,
		HTML: fmt.Sprintf(`<!doctype html><title>Starting</title><h1>Starting</h1><img src="%s/loading-ready.svg" alt="">`, server.URL),
	})
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		if tasksReady.Load() {
			time.AfterFunc(250*time.Millisecond, app.Quit)
		}
	})
	onDesktopReady(window, func() {
		starts.Add(1)
		if !loadingReady.Load() {
			startedEarly.Store(true)
		}
		application.InvokeAsync(func() { window.SetURL(server.URL + "/tasks") })
	})
	deadline := time.AfterFunc(15*time.Second, app.Quit)
	defer deadline.Stop()
	if err := app.Run(); err != nil {
		t.Fatal(err)
	}
	if startedEarly.Load() {
		t.Error("backend started before the initial loading document was ready; navigation can be overwritten by initial HTML")
	}
	if got := starts.Load(); got != 1 {
		t.Errorf("backend starts = %d, want exactly 1 across initial and task-page runtime events", got)
	}
	if !tasksReady.Load() {
		t.Error("task document did not load within the original 15-second budget")
	}
}
