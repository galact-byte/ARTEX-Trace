//go:build desktop && (windows || linux || darwin)

package main

import (
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func onDesktopReady(window *application.WebviewWindow, start func()) {
	var loaded events.WindowEventType
	switch runtime.GOOS {
	case "windows":
		loaded = events.Windows.WebViewNavigationCompleted
	case "darwin":
		loaded = events.Mac.WebViewDidFinishNavigation
	case "linux":
		loaded = events.Linux.WindowLoadFinished
	}
	var once sync.Once
	// The static loading document has no frontend SDK to emit WindowRuntimeReady.
	window.OnWindowEvent(loaded, func(*application.WindowEvent) {
		once.Do(start)
	})
}
