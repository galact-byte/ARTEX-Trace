//go:build windows || linux || darwin

package portablepg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableDatabaseRejectsCorruptOwnershipWithoutChangingData(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	for _, name := range []string{"initdb", "pg_ctl", "postgres"} {
		if err := os.WriteFile(filepath.Join(bin, executableName(name)), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := []byte(`{"version":1,"password":"invalid","port":5432}`)
	statePath := filepath.Join(root, "cluster.json")
	if err := os.WriteFile(statePath, state, 0600); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := Start(t.Context(), bin, root); err == nil || !strings.Contains(err.Error(), "归属配置损坏") {
			t.Fatalf("attempt %d: wanted corrupt-state rejection with released lock, got %v", attempt, err)
		}
	}
	if data, err := os.ReadFile(statePath); err != nil || string(data) != string(state) {
		t.Fatalf("ownership state changed: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "pgdata")); !os.IsNotExist(err) {
		t.Fatalf("cluster was created despite corrupt ownership: %v", err)
	}
}
