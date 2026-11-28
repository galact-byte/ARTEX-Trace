// Package startuptrace records phase boundaries without logging credentials or
// command arguments. An unmatched starting record locates a blocked phase.
package startuptrace

import (
	"log"
	"time"
)

func Begin(stage string) func(error) {
	started := time.Now()
	log.Printf("[startup] stage=%s status=starting", stage)
	return func(err error) {
		status := "ok"
		if err != nil {
			status = "error"
		}
		log.Printf("[startup] stage=%s status=%s elapsed_ms=%d", stage, status, time.Since(started).Milliseconds())
	}
}
