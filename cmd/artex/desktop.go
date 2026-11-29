//go:build desktop && (windows || linux || darwin)

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/internal/backend"
	"github.com/Autumn-27/artex/internal/desktop"
	"github.com/Autumn-27/artex/internal/portablepg"
	"github.com/Autumn-27/artex/internal/startuptrace"
	"github.com/Autumn-27/artex/selfupdate"
	"github.com/Autumn-27/artex/server"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const desktopBuild = true

func runDesktop(dataDir, proxy string) int {
	if config.BaseDir() == "" {
		desktopError(fmt.Errorf("无法确定客户端的用户数据目录"), "")
		return 1
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		desktopError(err, "")
		return 1
	}
	logDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		desktopError(err, "")
		return 1
	}
	logPath := filepath.Join(logDir, "desktop.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		desktopError(err, "")
		return 1
	}
	defer logFile.Close()
	server.StartLogCapture()
	log.SetOutput(io.MultiWriter(log.Writer(), logFile))
	log.Printf("ARTEX Trace %s desktop starting (data=%s)", version, dataDir)

	action, state := selfupdate.Bootstrap()
	server.SetBootUpdateState(state)
	if action == selfupdate.Restart {
		if selfupdate.HasBundle() {
			if err := selfupdate.RestartAfterShutdown(); err != nil {
				desktopError(err, logPath)
				return 1
			}
			return 0
		}
		return relaunchDesktop()
	}

	ctx, shutdown := context.WithCancelCause(context.Background())
	var service *backend.Runtime
	var database *portablepg.Runtime
	var startup sync.WaitGroup
	var startupMu sync.Mutex
	var closing bool
	var closeOnce sync.Once
	var closeErr error
	var code atomic.Int32
	stop := func() {
		closeOnce.Do(func() {
			startupMu.Lock()
			closing = true
			shutdown(agent.AbortShutdown)
			startupMu.Unlock()
			startup.Wait()
			if service != nil {
				closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := service.Close(closeCtx); err != nil {
					log.Printf("[desktop] shutdown: %v", err)
					closeErr = err
				}
			}
			if database != nil {
				if err := database.Close(); err != nil {
					log.Printf("[desktop] database shutdown: %v", err)
					closeErr = err
				}
			}
			log.Println("[desktop] shutdown complete")
		})
	}
	defer stop()

	identity := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataDir))))
	var window *application.WebviewWindow
	var mainWindow atomic.Pointer[application.WebviewWindow]
	app := application.New(application.Options{
		Name:                        "ARTEX Trace",
		Description:                 "安全测试工作台",
		Logger:                      slog.New(slog.NewTextHandler(logFile, nil)),
		DisableDefaultSignalHandler: desktopDisableSignalHandler,
		OnShutdown:                  stop,
		ErrorHandler: func(err error) {
			log.Printf("[desktop] %v", err)
			desktopError(err, logPath)
		},
		Windows: application.WindowsOptions{
			WebviewUserDataPath:   filepath.Join(dataDir, "webview"),
			WebviewBrowserPath:    desktopRuntimePath(),
			AdditionalBrowserArgs: desktopBrowserArgs(),
		},
		Mac:   application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Linux: application.LinuxOptions{ApplicationID: "io.github.galactbyte.artextrace"},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:      fmt.Sprintf("ARTEXTrace-%x", identity[:12]),
			EncryptionKey: identity,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if current := mainWindow.Load(); current != nil {
					current.Restore()
					current.Focus()
				}
			},
		},
	})
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ARTEX Trace · 正在启动", Width: 1280, Height: 820, MinWidth: 800, MinHeight: 600,
		HTML:             desktopLoadingHTML,
		BackgroundColour: application.NewRGB(250, 250, 250),
		DevToolsEnabled:  false,
	})
	mainWindow.Store(window)
	onDesktopReady(window, func() {
		startupMu.Lock()
		if closing {
			startupMu.Unlock()
			return
		}
		startup.Add(1)
		startupMu.Unlock()
		go func() {
			defer startup.Done()
			// The recording proxy also uses a free loopback port in desktop mode.
			if proxy == "127.0.0.1:8788" {
				proxy = "127.0.0.1:0"
			}
			var dsn string
			finishResources := startuptrace.Begin("desktop.resources")
			err = desktop.PrepareResources(config.BaseDir(), config.ResourceDir())
			finishResources(err)
			if err == nil {
				if configured, _, configErr := config.PostgresDSN(); configErr == nil {
					dsn = configured
				} else {
					finishDatabase := startuptrace.Begin("desktop.portable_database")
					database, err = portablepg.Start(ctx, filepath.Join(config.ResourceDir(), "pgsql", "bin"), filepath.Join(dataDir, "portable-postgres"))
					finishDatabase(err)
					if err == nil {
						dsn = database.DSN
					}
				}
			}
			if err == nil {
				service, err = desktop.Start(ctx, backend.Options{
					DataDir: dataDir, Proxy: proxy, SkillDir: config.SkillDir(), KeyDir: config.BaseDir(), DatabaseDSN: dsn, AutomaticUpdates: true,
				})
			}
			if err != nil {
				code.Store(1)
				log.Printf("[desktop] startup failed: %v", err)
				application.InvokeAsync(func() {
					desktopError(err, logPath)
					app.Quit()
				})
				return
			}
			application.InvokeAsync(func() {
				if ctx.Err() == nil {
					window.SetTitle("ARTEX Trace")
					window.SetURL(service.LaunchURL)
					log.Printf("[startup] stage=desktop.navigation status=requested")
				}
			})
			settle := time.AfterFunc(selfupdate.SettleDelay, selfupdate.Settle)
			defer settle.Stop()
			select {
			case <-ctx.Done():
				return
			case <-server.RestartRequested():
				code.Store(selfupdate.ExitRestart)
			case serveErr := <-service.Errors:
				if serveErr != nil {
					log.Printf("[desktop] HTTP server failed: %v", serveErr)
					code.Store(1)
				}
			}
			application.InvokeAsync(app.Quit)
		}()
	})
	if err := app.Run(); err != nil {
		log.Printf("[desktop] window failed: %v", err)
		desktopError(err, logPath)
		code.Store(1)
	}
	stop()
	if closeErr != nil {
		desktopError(fmt.Errorf("服务或数据库未安全关闭，未执行更新: %w", closeErr), logPath)
		return 1
	}
	if code.Load() == selfupdate.ExitRestart {
		if selfupdate.HasBundle() {
			if err := selfupdate.RestartAfterShutdown(); err != nil {
				desktopError(err, logPath)
				return 1
			}
			return 0
		}
		return relaunchDesktop()
	}
	return int(code.Load())
}

func desktopRuntimePath() string {
	path := filepath.Join(config.BaseDir(), "runtime", "webview2")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func relaunchDesktop() int {
	executable, err := os.Executable()
	if err == nil {
		err = exec.Command(executable, os.Args[1:]...).Start()
	}
	if err != nil {
		desktopError(fmt.Errorf("重新启动失败: %w", err), "")
		return 1
	}
	return 0
}

const desktopLoadingHTML = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><title>ARTEX Trace</title><style>:root{color-scheme:light dark;--gap:24px}body{font-family:"Microsoft YaHei",sans-serif;background:#fafafa;color:#171717;margin:0;min-height:100vh;display:grid;place-items:center}main{padding:var(--gap);max-width:560px}h1{font-size:24px;font-weight:600}p{line-height:1.6}</style><main><h1>ARTEX Trace</h1><p role="status">正在启动本地服务，请稍候。</p></main></html>`
