//go:build windows

// Package portablepg owns the database cluster shipped with the desktop build.
package portablepg

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/internal/fileops"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/sys/windows"
)

type clusterState struct {
	Version  int    `json:"version"`
	Password string `json:"password"`
	Port     int    `json:"port"`
}

type Runtime struct {
	DSN       string
	bin, root string
	pgRoot    string
	paths     []func() error
	lock      *os.File
	closeOnce sync.Once
	closeErr  error
}

func Start(ctx context.Context, bin, root string) (_ *Runtime, err error) {
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"initdb.exe", "pg_ctl.exe", "postgres.exe"} {
		if _, err := os.Stat(filepath.Join(bin, name)); err != nil {
			return nil, fmt.Errorf("缺少便携数据库程序 %s: %w", name, err)
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".owner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		_ = lock.Close()
		return nil, errors.New("此数据目录已有客户端使用，请先关闭原窗口")
	}
	run := &Runtime{bin: bin, root: root, lock: lock}
	started := false
	defer func() {
		if err != nil {
			if started {
				err = errors.Join(err, run.Close())
			} else {
				_ = lock.Close()
				for _, cleanup := range run.paths {
					_ = cleanup()
				}
			}
		}
	}()
	statePath := filepath.Join(root, "cluster.json")
	var state clusterState
	data, readErr := os.ReadFile(statePath)
	if readErr == nil {
		if err := json.Unmarshal(data, &state); err != nil || state.Version != 1 || len(state.Password) != 64 || state.Port < 1 || state.Port > 65535 {
			return nil, errors.New("便携数据库归属配置损坏，已停止启动以保护原数据")
		}
	} else if errors.Is(readErr, os.ErrNotExist) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Name() != ".owner.lock" {
				return nil, errors.New("目录包含未登记的数据，拒绝初始化或覆盖")
			}
		}
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return nil, err
		}
		state = clusterState{Version: 1, Password: hex.EncodeToString(secret[:])}
	} else {
		return nil, readErr
	}
	// Keep bin, lib and share under the same ASCII installation entry so
	// PostgreSQL can discover its bootstrap resources relative to the EXE.
	installation := filepath.Dir(bin)
	for _, path := range []*string{&installation, &root} {
		mapped, cleanup, mapErr := postgresPath(*path)
		if mapErr != nil {
			return nil, mapErr
		}
		*path = mapped
		run.paths = append(run.paths, cleanup)
	}
	run.bin = filepath.Join(installation, filepath.Base(bin))
	run.pgRoot = root
	cluster := filepath.Join(root, "pgdata")
	running := run.command(ctx, "pg_ctl.exe", "status", "-D", cluster) == nil
	if !running {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		state.Port = listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
	}
	data, _ = json.MarshalIndent(state, "", "  ")
	if err := save(statePath, data); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(cluster, "PG_VERSION")); errors.Is(err, os.ErrNotExist) {
		if entries, err := os.ReadDir(cluster); err == nil && len(entries) > 0 {
			return nil, errors.New("数据库初始化未完成，保留现场；请查看 portable-postgres/command.log")
		}
		passwordFile := filepath.Join(root, ".init-password")
		if err := os.WriteFile(passwordFile, []byte(state.Password), 0600); err != nil {
			return nil, err
		}
		defer os.Remove(passwordFile)
		// initdb embeds Windows ANSI resource paths in its bootstrap SQL. Keep
		// that bootstrap encoding-neutral; the application database is UTF-8.
		if err := run.command(ctx, "initdb.exe", "-D", cluster, "-U", "artex", "--auth=scram-sha-256", "--pwfile="+passwordFile, "-E", "SQL_ASCII", "--locale=C"); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if !running {
		// pg_ctl forwards this string to PostgreSQL. Paths are passed separately
		// in argv so Chinese, whitespace and CMD metacharacters remain literal.
		options := fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1 -c password_encryption=scram-sha-256", state.Port)
		// 启动命令报错或取消时，数据库子进程也可能已启动，须先登记回收责任。
		started = true
		if err := run.command(ctx, "pg_ctl.exe", "start", "-D", cluster, "-l", filepath.Join(root, "postgres.log"), "-o", options, "-w", "-t", "45"); err != nil {
			return nil, err
		}
	}
	u := &url.URL{Scheme: "postgres", User: url.UserPassword("artex", state.Password), Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(state.Port)), Path: "/postgres", RawQuery: "sslmode=disable&connect_timeout=5"}
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var actual string
	if err := db.QueryRowContext(ctx, "SHOW data_directory").Scan(&actual); err != nil {
		return nil, fmt.Errorf("验证数据库归属: %w", err)
	}
	if !utf8.ValidString(actual) && len(actual) > 0 {
		// PostgreSQL's Windows build reports paths in the process ANSI codepage,
		// even when the SQL connection and database use UTF-8.
		text := []byte(actual)
		wide := make([]uint16, len(text)+1)
		count, decodeErr := windows.MultiByteToWideChar(windows.GetACP(), 0, &text[0], int32(len(text)), &wide[0], int32(len(wide)))
		if decodeErr != nil {
			return nil, fmt.Errorf("解码数据库目录: %w", decodeErr)
		}
		actual = windows.UTF16ToString(wide[:count])
	}
	actualInfo, actualErr := os.Stat(actual)
	clusterInfo, clusterErr := os.Stat(cluster)
	if actualErr != nil || clusterErr != nil || !os.SameFile(actualInfo, clusterInfo) {
		return nil, fmt.Errorf("端口上的数据库不属于当前目录，拒绝连接（实际 %q，预期 %q）", actual, cluster)
	}
	started = true
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname='artex')").Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err := db.ExecContext(ctx, "CREATE DATABASE artex TEMPLATE template0 ENCODING 'UTF8'"); err != nil {
			return nil, err
		}
	}
	u.Path = "/artex"
	run.DSN = u.String()
	return run, nil
}

func (r *Runtime) command(ctx context.Context, name string, args ...string) error {
	log, err := os.OpenFile(filepath.Join(r.root, "command.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(r.bin, name), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s 失败（%w），请查看 %s", name, err, filepath.Join(r.root, "command.log"))
	}
	return nil
}

func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		cluster := filepath.Join(r.pgRoot, "pgdata")
		r.closeErr = r.command(ctx, "pg_ctl.exe", "stop", "-D", cluster, "-m", "fast", "-w", "-t", "30")
		if r.closeErr != nil {
			var status *exec.ExitError
			// pg_ctl status 的退出码 3 明确表示未运行；其他错误仍保留目录入口。
			if errors.As(r.command(ctx, "pg_ctl.exe", "status", "-D", cluster), &status) && status.ExitCode() == 3 {
				r.closeErr = nil
			}
		}
		if r.closeErr == nil {
			for _, cleanup := range r.paths {
				r.closeErr = errors.Join(r.closeErr, cleanup())
			}
		}
		r.closeErr = errors.Join(r.closeErr, r.lock.Close())
	})
	return r.closeErr
}

func save(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".cluster-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return fileops.Rename(file.Name(), path)
}
