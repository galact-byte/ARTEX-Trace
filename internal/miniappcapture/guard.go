package miniappcapture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type GuardInput struct {
	Env     Environment `json:"environment"`
	Dir     string      `json:"dir"`
	Domains []string    `json:"domains"`
	Seconds int         `json:"seconds"`
	Parent  int         `json:"parent"`
	Consent bool        `json:"consent"`
}

func (g GuardInput) validate() error {
	if !g.Consent || g.Parent <= 0 || !filepath.IsAbs(g.Dir) || g.Seconds < 5 || g.Seconds > 180 {
		return errors.New("需要明确授权、任务目录、存活父进程及5–180秒采集时限")
	}
	return ValidateDomains(g.Domains)
}
func writeStatus(dir string, state SessionResult) error {
	data, _ := json.MarshalIndent(state, "", "  ")
	p := filepath.Join(dir, "capture-status.json")
	if err := os.WriteFile(p+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// Capture runs a separate bounded owner so closing the application cannot bypass cleanup.
func Capture(ctx context.Context, exe string, input GuardInput) (SessionResult, error) {
	if err := input.validate(); err != nil {
		return SessionResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SessionResult{}, err
	}
	data, _ := json.Marshal(input)
	file := filepath.Join(input.Dir, "capture-input.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		return SessionResult{}, err
	}
	cmd := exec.Command(exe, "--miniapp-capture-helper", file)
	hideCommand(cmd)
	log, err := os.OpenFile(filepath.Join(input.Dir, "guard.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return SessionResult{}, err
	}
	defer log.Close()
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		return SessionResult{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var cancellation error
	select {
	case err = <-done:
	case <-ctx.Done():
		cancellation = ctx.Err()
		// Signal, do not kill: the independent owner must still restore routing.
		if e := os.WriteFile(filepath.Join(input.Dir, "capture-stop"), nil, 0600); e != nil {
			return SessionResult{}, errors.Join(cancellation, e)
		}
		select {
		case err = <-done:
		case <-time.After(30 * time.Second):
			return SessionResult{}, errors.Join(cancellation, errors.New("采集守护进程仍在执行有界恢复，请核对capture-status.json；未强杀"))
		}
	}
	var state SessionResult
	raw, readErr := os.ReadFile(filepath.Join(input.Dir, "capture-status.json"))
	if readErr == nil {
		readErr = json.Unmarshal(raw, &state)
	}
	if readErr != nil {
		return state, errors.Join(err, cancellation, readErr)
	}
	if !state.Restored {
		return state, errors.Join(cancellation, errors.New("临时分流尚未核验恢复: "+state.Error))
	}
	if state.Error != "" {
		return state, errors.Join(cancellation, errors.New(state.Error))
	}
	return state, errors.Join(cancellation, err)
}
func RunHelper(args []string) (bool, int) {
	if len(args) == 0 || args[0] != "--miniapp-capture-helper" {
		return false, 0
	}
	if len(args) != 2 {
		return true, 2
	}
	raw, err := os.ReadFile(args[1])
	if err != nil || len(raw) > 32*1024 {
		return true, 2
	}
	var in GuardInput
	if json.Unmarshal(raw, &in) != nil || in.validate() != nil {
		return true, 2
	}
	if filepath.Clean(args[1]) != filepath.Join(filepath.Clean(in.Dir), "capture-input.json") {
		return true, 2
	}
	unlock, err := acquireCapture()
	if err != nil {
		_ = writeStatus(in.Dir, SessionResult{State: "unavailable", Restored: true, Error: err.Error()})
		return true, 1
	}
	defer unlock()
	alive, closeParent, err := parentWatch(in.Parent)
	if err != nil {
		_ = writeStatus(in.Dir, SessionResult{State: "cancelled", Restored: true, Error: "任务所属进程已退出"})
		return true, 1
	}
	defer closeParent()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(in.Seconds+135)*time.Second)
	defer cancel()
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, e := os.Stat(filepath.Join(in.Dir, "capture-stop"))
				if !alive() || e == nil {
					cancel()
					return
				}
			}
		}
	}()
	port, err := FreePort()
	if err != nil {
		_ = writeStatus(in.Dir, SessionResult{State: "unavailable", Restored: true, Error: err.Error()})
		return true, 1
	}
	recorder := &BurpRecorder{Env: in.Env, Dir: in.Dir, Domains: in.Domains, Port: port}
	// Re-discover the current pipe; it can change after a proxy restart.
	pipe, err := DiscoverPipe()
	if err != nil {
		_ = writeStatus(in.Dir, SessionResult{State: "unavailable", Restored: true, Error: err.Error()})
		return true, 1
	}
	route := &Route{API: NewClient(pipe), Source: in.Env.Source, Name: fmt.Sprintf("artex-miniapp-%012x", os.Getpid()), Domains: in.Domains, Port: port}
	state := RunSession(ctx, time.Duration(in.Seconds)*time.Second, route, recorder, func() {
		if writeStatus(in.Dir, SessionResult{State: "capturing"}) != nil {
			cancel()
		}
	})
	if writeStatus(in.Dir, state) != nil {
		return true, 1
	}
	if state.Error != "" || !state.Restored {
		return true, 1
	}
	return true, 0
}
