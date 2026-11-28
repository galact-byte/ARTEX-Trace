package server

import (
	"log"
	"time"

	"github.com/Autumn-27/artex/selfupdate"
)

// StartUpdateChecks only fetches public release metadata. Installation always
// requires an authenticated user request and a separate idle restart admission.
func (s *Server) StartUpdateChecks() {
	s.startBackground(func() {
		timer := time.NewTimer(15 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
			}
			client := selfupdate.NewClient(s.m.GlobalProxy())
			release, err := relCache.get(s.ctx, client, false)
			if err != nil {
				if s.ctx.Err() == nil {
					log.Printf("[update] 自动检查失败: %v", err)
				}
			} else if cmp, ok := selfupdate.CompareVersions(BuildVersion, release.TagName); ok && cmp < 0 {
				log.Printf("[update] 发现新版本 %s，请在系统配置中查看并确认更新", release.TagName)
			}
			timer.Reset(6 * time.Hour)
		}
	})
}
