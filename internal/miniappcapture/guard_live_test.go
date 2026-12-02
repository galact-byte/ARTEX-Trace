package miniappcapture

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMiniappLiveGuardCancellationRestoresOwnedRouting(t *testing.T) {
	if os.Getenv("ARTEX_TEST_MINIAPP_GUARD") != "1" || os.Getenv("ARTEX_TEST_MINIAPP_APPROVED") != "1" {
		t.Skip("requires explicit approval for temporary routing of the existing two authorized domains")
	}
	exe, evidence := os.Getenv("ARTEX_TEST_MINIAPP_EXE"), os.Getenv("ARTEX_TEST_MINIAPP_EVIDENCE")
	if !filepath.IsAbs(exe) || !filepath.IsAbs(evidence) {
		t.Fatal("existing candidate and independent evidence directory must be absolute")
	}
	env, err := LoadEnvironment(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
	defer cancel()
	route := &Route{API: NewClient(env.Pipe)}
	before, err := route.rules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selections, err := route.selections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(env.Source)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(evidence, "guard-cancel-live-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("guard evidence:", dir)
	input := GuardInput{Env: env, Dir: dir, Domains: []string{"p.kuaidi100.com", "cdn.kuaidi100.com"}, Seconds: 30, Consent: true, Parent: os.Getpid()}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	inputFile := filepath.Join(dir, "capture-input.json")
	if err := os.WriteFile(inputFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "guard.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(exe, "--miniapp-capture-helper", inputFile)
	hideCommand(cmd)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	defer func() {
		if !finished {
			_ = os.WriteFile(filepath.Join(dir, "capture-stop"), nil, 0600)
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Error("guard still restoring; not forcibly killed")
			}
		}
	}()
	for {
		data, _ := os.ReadFile(filepath.Join(dir, "capture-status.json"))
		var state SessionResult
		_ = json.Unmarshal(data, &state)
		if state.State == "capturing" {
			active, err := route.rules(ctx)
			if err != nil || len(active) != len(before)+2 || !reflect.DeepEqual(active[2:], before) {
				t.Fatalf("temporary rules did not preserve original routing: count=%d error=%v", len(active), err)
			}
			for _, rule := range active[:2] {
				if rule.Type != "and" || rule.Proxy == "" {
					t.Fatal("temporary rule was not a scoped conjunction")
				}
			}
			break
		}
		select {
		case err := <-done:
			finished = true
			t.Fatalf("guard exited before routing became active: %v status=%+v", err, state)
		case <-ctx.Done():
			t.Fatal("guard did not enter bounded capture before deadline")
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "capture-stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		finished = true
	case <-time.After(30 * time.Second):
		t.Fatal("guard cancellation did not finish bounded recovery")
	}
	var state SessionResult
	data, err := os.ReadFile(filepath.Join(dir, "capture-status.json"))
	if err != nil || json.Unmarshal(data, &state) != nil || state.State != "cancelled" || !state.Restored {
		t.Fatalf("cancellation did not record restored routing: %s error=%v", data, err)
	}
	cleanup, closeCleanup := context.WithTimeout(context.Background(), 10*time.Second)
	defer closeCleanup()
	after, err := route.rules(cleanup)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("live rules were not restored: %v", err)
	}
	afterSelections, err := route.selections(cleanup)
	if err != nil || !reflect.DeepEqual(selections, afterSelections) {
		t.Fatalf("user proxy selections were not preserved: %v", err)
	}
	afterSource, err := os.ReadFile(env.Source)
	if err != nil || sha256.Sum256(source) != sha256.Sum256(afterSource) {
		t.Fatal("user source configuration changed")
	}
	t.Logf("real candidate guard cancelled; original rules=%d; selectors preserved=%d; source unchanged; no window input or request generation", len(before), len(selections))
}
