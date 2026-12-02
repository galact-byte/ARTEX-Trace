package miniappcapture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if handled, code := RunHelper(os.Args[1:]); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}
func TestCaptureRejectsCancellationBeforeCreatingHelper(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Capture(ctx, "does-not-exist", GuardInput{Dir: dir, Domains: []string{"m.kuaidi100.com"}, Seconds: 10, Parent: os.Getpid(), Consent: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("wanted cancellation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "capture-input.json")); !os.IsNotExist(err) {
		t.Fatal("cancelled call created helper input")
	}
}
func TestGuardRequiresExplicitBoundedConsent(t *testing.T) {
	base := GuardInput{Dir: t.TempDir(), Domains: []string{"m.kuaidi100.com"}, Seconds: 10, Parent: os.Getpid(), Consent: true}
	if err := base.validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*GuardInput){func(g *GuardInput) { g.Consent = false }, func(g *GuardInput) { g.Parent = 0 }, func(g *GuardInput) { g.Seconds = 181 }, func(g *GuardInput) { g.Seconds = 0 }, func(g *GuardInput) { g.Domains = []string{"*.kuaidi100.com"} }} {
		in := base
		change(&in)
		if in.validate() == nil {
			t.Fatal("unsafe guard accepted")
		}
	}
	if handled, code := RunHelper([]string{"--miniapp-capture-helper"}); !handled || code == 0 {
		t.Fatal("malformed helper arguments accepted")
	}
}
func TestRecorderLiveExistingRuntime(t *testing.T) {
	if os.Getenv("ARTEX_TEST_MINIAPP_RECORDER") != "1" {
		t.Skip("requires explicitly enabled existing Burp/Java runtime; no routing changes")
	}
	dir, err := os.MkdirTemp(os.Getenv("ARTEX_TEST_MINIAPP_EVIDENCE"), "recorder-live-")
	if err != nil {
		t.Fatal(err)
	}
	port, err := FreePort()
	if err != nil {
		t.Fatal(err)
	}
	r := &BurpRecorder{Env: Environment{Java: os.Getenv("ARTEX_TEST_MINIAPP_JAVA"), BurpJar: os.Getenv("ARTEX_MINIAPP_BURP_JAR")}, Dir: dir, Port: port, Domains: []string{"m.kuaidi100.com", "m.kuaidihelp.com"}}
	defer func() {
		if err := r.Stop(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Log("recorder evidence:", dir)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Log("passive loopback listener and existing trusted CA verified; no routing applied")
}
