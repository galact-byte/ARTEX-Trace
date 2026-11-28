package desktop

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/internal/backend"
)

func TestRestartKeepsOriginAndBusyPortSelectsAnother(t *testing.T) {
	dir := t.TempDir()
	options := backend.Options{DataDir: filepath.Join(dir, "data"), KeyDir: dir, SkillDir: dir}
	run, err := Start(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	origin := run.URL
	if err := run.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	run, err = Start(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if run.URL != origin {
		t.Errorf("restart changed login origin: %s -> %s", origin, run.URL)
	}
	if err := run.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	occupied, err := net.Listen("tcp", origin[len("http://"):])
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	run, err = Start(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close(context.Background())
	if run.URL == origin {
		t.Fatal("desktop reused an occupied listener")
	}
}

func TestCorruptPortPreferenceFallsBackToLoopback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"port":999999}`), 0600); err != nil {
		t.Fatal(err)
	}
	run, err := Start(context.Background(), backend.Options{DataDir: dir, KeyDir: dir, SkillDir: dir, Address: "0.0.0.0:1"})
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close(context.Background())
	host, _, err := net.SplitHostPort(run.URL[len("http://"):])
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("desktop exposed a non-loopback listener: %s (%v)", run.URL, err)
	}
}
