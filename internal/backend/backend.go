// Package backend owns the HTTP and worker lifetime shared by desktop and server builds.
package backend

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Autumn-27/artex/internal/startuptrace"
	"github.com/Autumn-27/artex/server"
)

type Options struct {
	Address          string
	DataDir          string
	Proxy            string
	SkillDir         string
	KeyDir           string
	DatabaseDSN      string
	DesktopToken     string
	AutomaticUpdates bool
}

type Runtime struct {
	URL       string
	LaunchURL string
	Errors    <-chan error
	http      *http.Server
	manager   *server.Manager
	cancel    context.CancelFunc
	serveDone chan struct{}
	closeOnce sync.Once
	closeErr  error
}

func Start(parent context.Context, options Options) (_ *Runtime, err error) {
	finishListen := startuptrace.Begin("backend.listen")
	listener, err := net.Listen("tcp", options.Address)
	finishListen(err)
	if err != nil {
		return nil, fmt.Errorf("监听地址 %s: %w", options.Address, err)
	}
	defer func() {
		if err != nil {
			_ = listener.Close()
		}
	}()
	ctx, cancel := context.WithCancel(parent)
	var manager *server.Manager
	finishManager := startuptrace.Begin("backend.manager")
	if options.DatabaseDSN != "" {
		manager, err = server.NewManagerDatabase(options.DataDir, options.Proxy, options.DatabaseDSN)
	} else {
		manager, err = server.NewManager(options.DataDir, options.Proxy)
	}
	finishManager(err)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("打开数据目录: %w", err)
	}
	origin := "http://" + listener.Addr().String()
	var handler *server.Server
	finishHandler := startuptrace.Begin("backend.handler")
	if options.DesktopToken != "" {
		handler, err = server.NewDesktopChecked(ctx, manager, options.SkillDir, options.DataDir, options.KeyDir, origin, options.DesktopToken)
	} else {
		handler, err = server.NewChecked(ctx, manager, options.SkillDir, options.DataDir, options.KeyDir)
	}
	finishHandler(err)
	if err != nil {
		cancel()
		_ = manager.Close()
		return nil, err
	}
	if options.AutomaticUpdates {
		handler.StartUpdateChecks()
	}
	serveErrors := make(chan error, 1)
	run := &Runtime{
		URL:       origin,
		LaunchURL: origin,
		Errors:    serveErrors,
		http:      &http.Server{Handler: handler.Handler(), ReadHeaderTimeout: 10 * time.Second},
		manager:   manager,
		cancel:    cancel,
		serveDone: make(chan struct{}),
	}
	if options.DesktopToken != "" {
		run.LaunchURL += "/function/tasks/#desktop_session=" + options.DesktopToken
	}
	go func() {
		defer close(run.serveDone)
		log.Printf("ARTEX Trace %s listening on %s (data=%s, workers=%d)", server.BuildVersion, run.URL, options.DataDir, manager.Workers())
		serveErr := run.http.Serve(listener)
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		serveErrors <- serveErr
	}()
	return run, nil
}

// Close first cancels model calls, then stops HTTP admission and drains workers
// before their database is closed. A second call waits for the same shutdown.
func (r *Runtime) Close(ctx context.Context) error {
	r.closeOnce.Do(func() {
		r.cancel()
		if err := r.http.Shutdown(ctx); err != nil {
			_ = r.http.Close()
			r.closeErr = err
		}
		// Shutdown can run before Serve has registered its listener. Wait for
		// Serve's deferred close so an immediate restart can reuse the origin.
		<-r.serveDone
		r.closeErr = errors.Join(r.closeErr, r.manager.Close())
	})
	return r.closeErr
}
