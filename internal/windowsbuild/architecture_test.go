package windowsbuild

import (
	"context"
	"strings"
	"testing"
)

func TestRejectUnsupportedWindowsArchitecture(t *testing.T) {
	err := Execute(context.Background(), t.TempDir(), []string{"-arch", "386"})
	if err == nil || !strings.Contains(err.Error(), "架构") {
		t.Fatalf("expected explicit unsupported-architecture rejection, got %v", err)
	}
}
