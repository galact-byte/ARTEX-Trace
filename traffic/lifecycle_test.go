package traffic

import (
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestCloseReleasesRunningRecordingProxy(t *testing.T) {
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	reservation.Close()
	tr, err := Open(t.TempDir(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	done := make(chan error, 1)
	go func() { done <- tr.Start() }()
	ready := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		c, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatal("proxy did not listen")
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("unexpected proxy exit: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close left the recording proxy listening")
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("proxy port not released: %v", err)
	}
	l.Close()
}
