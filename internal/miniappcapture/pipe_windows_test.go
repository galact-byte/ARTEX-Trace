//go:build windows

package miniappcapture

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestMiniappPipeRejectsRemoteOrOtherServices(t *testing.T) {
	for _, name := range []string{`\\remote\pipe\MihomoParty\mihomo-user-test`, `\\.\pipe\other-service`, `http://127.0.0.1:80`} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := NewClient(name).Call(ctx, "GET", "/version", nil, nil)
		cancel()
		if err == nil {
			t.Fatalf("unsafe pipe accepted: %q", name)
		}
	}
}
func TestMiniappLivePipeReadOnly(t *testing.T) {
	if os.Getenv("ARTEX_TEST_MINIAPP_PIPE") != "1" {
		t.Skip("requires explicit read-only local Mihomo probe")
	}
	pipe, err := DiscoverPipe()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var v json.RawMessage
	if err := NewClient(pipe).Call(ctx, "GET", "/version", nil, &v); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(v) {
		t.Fatal("invalid API response")
	}
	t.Logf("read-only named-pipe version: %s", v)
}
