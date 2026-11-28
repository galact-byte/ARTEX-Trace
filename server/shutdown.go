package server

import "github.com/Autumn-27/artex/agent"

// startBackground prevents admission from racing the shutdown wait.
func (s *Server) startBackground(fn func()) bool {
	s.backgroundMu.Lock()
	defer s.backgroundMu.Unlock()
	if s.closing {
		return false
	}
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		fn()
	}()
	return true
}

// Close drains server-owned work while the database is still available. The
// owner must stop admitting HTTP requests before closing the manager.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.backgroundMu.Lock()
		s.closing = true
		s.cancel()
		s.backgroundMu.Unlock()
		s.engine.shutdown()
		s.archiveWG.Wait()
		s.backgroundWG.Wait()
	})
}

func (e *Engine) shutdown() {
	e.deleteMu.Lock()
	e.closing.Store(true)
	e.runtimeMu.Lock()
	runtimes := make([]*taskRuntime, 0, len(e.runtimes))
	for _, rt := range e.runtimes {
		rt.cancel()
		runtimes = append(runtimes, rt)
	}
	e.runtimeMu.Unlock()
	e.deleteMu.Unlock()

	e.execMu.Lock()
	for _, cancel := range e.execCancel {
		cancel(agent.Causef("application_shutdown", "应用正在退出", "任务运行中断，可在下次启动后接管"))
	}
	e.execMu.Unlock()
	for _, rt := range runtimes {
		rt.wg.Wait()
	}
}
