//go:build desktop && (windows || linux || darwin)

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func onDesktopReady(window *application.WebviewWindow, start func()) {
	application.Get().Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		start()
	})
}
