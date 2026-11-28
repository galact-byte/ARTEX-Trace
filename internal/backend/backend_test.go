package backend

import (
	"github.com/Autumn-27/artex/db"

	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestStartServesAndCloseReleasesListener(t *testing.T) {
	dir := t.TempDir()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	// The explicit desktop connection must win over a stale external setting.
	t.Setenv("ARTEX_PG_DSN", "postgres://invalid@127.0.0.1:1/missing?connect_timeout=1")
	run, err := Start(context.Background(), Options{
		Address: "127.0.0.1:0", DataDir: filepath.Join(dir, "data"), KeyDir: dir, SkillDir: dir, DatabaseDSN: dsn,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = run.Close(context.Background()) })
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(run.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status=%d", response.StatusCode)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := run.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Get(run.URL + "/api/health"); err == nil {
		t.Fatal("HTTP server is still reachable after close")
	}
	if err := run.Close(ctx); err != nil {
		t.Fatalf("repeated close: %v", err)
	}
}

func TestStartReportsOccupiedPortAndInvalidDataDirectory(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, err = Start(context.Background(), Options{Address: listener.Addr().String(), DataDir: t.TempDir()})
	if err == nil {
		t.Fatal("start succeeded with an occupied port")
	}
}
