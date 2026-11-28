//go:build windows

package portablepg

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 子进程替身只模拟 pg_ctl 的进程边界；真实数据库生命周期由原有实机测试覆盖。
func init() {
	if os.Getenv("ARTEX_PG_START_HELPER") != "1" {
		return
	}
	var cluster string
	for i, arg := range os.Args[1:] {
		if arg == "-D" && i+2 < len(os.Args) {
			cluster = os.Args[i+2]
			break
		}
	}
	if cluster == "" {
		os.Exit(8)
	}
	mode := os.Getenv("ARTEX_PG_START_MODE")
	running := filepath.Join(cluster, "helper-running")
	if strings.EqualFold(filepath.Base(os.Args[0]), "initdb.exe") {
		if err := os.MkdirAll(cluster, 0700); err != nil {
			os.Exit(8)
		}
		if err := os.WriteFile(filepath.Join(cluster, "PG_VERSION"), []byte("16"), 0600); err != nil {
			os.Exit(8)
		}
		os.Exit(0)
	}
	if len(os.Args) < 2 {
		os.Exit(8)
	}
	fmt.Println("portable startup helper:", os.Args[1], mode)
	switch os.Args[1] {
	case "status":
		if _, err := os.Stat(running); err == nil {
			if mode == "status-fails" {
				os.Exit(1)
			}
			os.Exit(0)
		}
		os.Exit(3)
	case "start":
		if mode == "before-launch" {
			os.Exit(1)
		}
		if err := os.WriteFile(running, []byte("started before command result"), 0600); err != nil {
			os.Exit(8)
		}
		if mode == "cancel-after-launch" {
			time.Sleep(time.Minute)
		}
		os.Exit(1)
	case "stop":
		if err := os.WriteFile(filepath.Join(cluster, "helper-stop-attempted"), []byte("independent cleanup"), 0600); err != nil {
			os.Exit(8)
		}
		if mode == "stop-fails" || mode == "status-fails" {
			os.Exit(1)
		}
		if err := os.Remove(running); err != nil || mode == "stop-error-after-stop" {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(8)
}

func TestPortableStartFailureReconcilesLaunchedServer(t *testing.T) {
	for _, mode := range []string{"error-after-launch", "cancel-after-launch", "before-launch", "stop-fails", "status-fails", "stop-error-after-stop"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("ARTEX_PG_START_HELPER", "1")
			t.Setenv("ARTEX_PG_START_MODE", mode)
			parent := t.TempDir()
			bin := filepath.Join(parent, "bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			image, err := os.ReadFile(executable)
			if err != nil {
				t.Fatal(err)
			}
			// Windows 在测试进程存活时不能删除其映像的硬链接，使用独立测试副本。
			for _, name := range []string{"initdb.exe", "pg_ctl.exe", "postgres.exe"} {
				if err := os.WriteFile(filepath.Join(bin, name), image, 0700); err != nil {
					t.Fatal(err)
				}
			}
			root := filepath.Join(parent, "中文 😀 data")
			running := filepath.Join(root, "pgdata", "helper-running")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if mode == "cancel-after-launch" {
				go func() {
					ticker := time.NewTicker(10 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							if _, err := os.Stat(running); err == nil {
								cancel()
								return
							}
						}
					}
				}()
			}
			_, startupErr := Start(ctx, bin, root)
			if startupErr == nil {
				t.Fatal("failed startup was accepted")
			}
			cleanupFailed := mode == "stop-fails" || mode == "status-fails"
			if cleanupFailed && strings.Count(startupErr.Error(), "pg_ctl.exe") < 2 {
				t.Fatalf("cleanup failure was hidden from the caller: %v", startupErr)
			}
			_, runningErr := os.Stat(running)
			if !cleanupFailed && !os.IsNotExist(runningErr) {
				t.Fatalf("startup failure left its server running: %v", runningErr)
			}
			if mode != "before-launch" {
				if _, err := os.Stat(filepath.Join(root, "pgdata", "helper-stop-attempted")); err != nil {
					t.Fatalf("startup side effect was not reconciled: %v", err)
				}
			}
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			aliases := 0
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".artex-pg-") {
					aliases++
				}
			}
			if cleanupFailed {
				if runningErr != nil || aliases == 0 {
					t.Fatal("failed cleanup discarded the running server's directory entry")
				}
			} else if aliases != 0 {
				t.Fatalf("stopped startup left %d temporary directory entries", aliases)
			}
			if !cleanupFailed {
				// 重试仍应到达启动阶段，而不是报已有客户端。
				t.Setenv("ARTEX_PG_START_MODE", "before-launch")
				_, retryErr := Start(t.Context(), bin, root)
				if retryErr == nil || strings.Contains(retryErr.Error(), "已有客户端") {
					t.Fatalf("failed startup did not release ownership: %v", retryErr)
				}
			}
		})
	}
}
