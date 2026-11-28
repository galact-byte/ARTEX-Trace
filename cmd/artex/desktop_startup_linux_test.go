//go:build desktop && linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func TestMain(m *testing.M) {
	// GTK must run on the process's original main thread, not a test goroutine.
	if mode := os.Getenv("ARTEX_NATIVE_STARTUP_PROBE"); mode != "" {
		if err := runDesktopStartupProbe(mode == "legacy"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestDesktopBackendWaitsForLoadingDocumentAndStartsOnce(t *testing.T) {
	output, err := runNativeDesktopStartupProbe(t, "fixed")
	t.Log(string(output))
	if err != nil {
		t.Fatalf("native startup probe failed within the original 15-second budget: %v", err)
	}
}

func TestDesktopStartupRegressionRejectsLegacyOrder(t *testing.T) {
	output, err := runNativeDesktopStartupProbe(t, "legacy")
	t.Log(string(output))
	if err == nil || !strings.Contains(string(output), "backend started before the initial loading document was ready") {
		t.Fatalf("legacy order did not produce the expected startup-readiness failure: %v", err)
	}
}

func runNativeDesktopStartupProbe(t *testing.T, mode string) ([]byte, error) {
	t.Helper()
	if os.Getenv("DISPLAY") == "" {
		t.Skip("requires the isolated native startup-check display")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable)
	cmd.Env = append(os.Environ(), "ARTEX_NATIVE_STARTUP_PROBE="+mode)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}

func runDesktopStartupProbe(legacy bool) error {
	var loadingReady, tasksReady, startedEarly atomic.Bool
	var starts atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/loading-ready.svg", func(w http.ResponseWriter, _ *http.Request) {
		// Keep a fast backend ahead of the initial document without delaying startup itself.
		time.Sleep(150 * time.Millisecond)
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
	window.OnWindowEvent(events.Linux.WindowLoadFinished, func(*application.WindowEvent) {
		fmt.Fprintf(os.Stdout, "native document finished: loading_ready=%t tasks_ready=%t\n", loadingReady.Load(), tasksReady.Load())
		if tasksReady.Load() || (startedEarly.Load() && loadingReady.Load()) {
			time.AfterFunc(250*time.Millisecond, app.Quit)
		}
	})
	start := func() {
		count := starts.Add(1)
		ready := loadingReady.Load()
		fmt.Fprintf(os.Stdout, "backend start %d: loading_document_ready=%t\n", count, ready)
		if !ready {
			startedEarly.Store(true)
		}
		application.InvokeAsync(func() { window.SetURL(server.URL + "/tasks") })
	}
	if legacy {
		// Keep the former call-site order as a negative control for this native probe.
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { start() })
	} else {
		onDesktopReady(window, start)
	}
	if err := app.Run(); err != nil {
		return err
	}
	var problems []error
	if startedEarly.Load() {
		problems = append(problems, errors.New("backend started before the initial loading document was ready; navigation can be overwritten by initial HTML"))
	}
	if got := starts.Load(); got != 1 {
		problems = append(problems, fmt.Errorf("backend starts = %d, want exactly 1 across initial and task-page load events", got))
	}
	if !tasksReady.Load() {
		problems = append(problems, errors.New("task document did not load within the original 15-second budget"))
	}
	return errors.Join(problems...)
}
