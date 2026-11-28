// Package desktop holds state shared between the Windows window and its backend.
package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/internal/backend"
	"github.com/Autumn-27/artex/internal/fileops"
)

type portPreference struct {
	Port int `json:"port"`
}

// Start keeps the HTTP origin stable for theme storage and creates a fresh
// private session for each desktop process.
func Start(ctx context.Context, options backend.Options) (*backend.Runtime, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, fmt.Errorf("创建本地会话: %w", err)
	}
	options.DesktopToken = hex.EncodeToString(secret[:])
	statePath := filepath.Join(options.DataDir, "desktop.json")
	var state portPreference
	data, err := os.ReadFile(statePath)
	if err == nil {
		_ = json.Unmarshal(data, &state)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取窗口配置: %w", err)
	}
	options.Address = "127.0.0.1:0"
	if state.Port > 0 && state.Port <= 65535 {
		options.Address = net.JoinHostPort("127.0.0.1", strconv.Itoa(state.Port))
	}
	run, err := backend.Start(ctx, options)
	var listenErr *net.OpError
	if errors.As(err, &listenErr) && listenErr.Op == "listen" && state.Port > 0 {
		options.Address = "127.0.0.1:0"
		run, err = backend.Start(ctx, options)
	}
	if err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(run.URL, "http://"))
	state.Port, _ = strconv.Atoi(port)
	data, _ = json.MarshalIndent(state, "", "  ")
	if err := savePreference(statePath, data); err != nil {
		_ = run.Close(context.Background())
		return nil, fmt.Errorf("保存窗口配置: %w", err)
	}
	return run, nil
}

func savePreference(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".desktop-*.tmp")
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
