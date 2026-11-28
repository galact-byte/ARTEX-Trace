//go:build desktop && (windows || linux || darwin)

package main

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func onDesktopReady(window *application.WebviewWindow, start func()) {
	var once sync.Once
	// ApplicationStarted can precede initial HTML; navigation must wait for that document.
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		once.Do(start)
	})
}
