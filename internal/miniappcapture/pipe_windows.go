//go:build windows

package miniappcapture

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type pipeConn struct{ *os.File }

func (p *pipeConn) LocalAddr() net.Addr           { return pipeAddress("local") }
func (p *pipeConn) RemoteAddr() net.Addr          { return pipeAddress(p.Name()) }
func (p *pipeConn) SetDeadline(t time.Time) error { return p.File.SetDeadline(t) }

type pipeAddress string

func (p pipeAddress) Network() string { return "named-pipe" }
func (p pipeAddress) String() string  { return string(p) }
func pipeDialer(pipe string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		const prefix = `\\.\pipe\MihomoParty\mihomo-`
		suffix := strings.TrimPrefix(pipe, prefix)
		if !strings.HasPrefix(pipe, prefix) || (!strings.HasPrefix(suffix, "user-") && !strings.HasPrefix(suffix, "admin-")) || strings.ContainsAny(suffix, `/\`) {
			return nil, errors.New("仅接受本机Mihomo Party命名管道")
		}
		name, err := windows.UTF16PtrFromString(pipe)
		if err != nil {
			return nil, err
		}
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
			if err == nil {
				return &pipeConn{os.NewFile(uintptr(handle), pipe)}, nil
			}
			if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
}
func DiscoverPipe() (string, error) {
	glob, _ := windows.UTF16PtrFromString(`\\.\pipe\*`)
	var data windows.Win32finddata
	handle, err := windows.FindFirstFile(glob, &data)
	if err != nil {
		return "", err
	}
	defer windows.FindClose(handle)
	found := []string{}
	for {
		name := windows.UTF16ToString(data.FileName[:])
		if strings.HasPrefix(name, `MihomoParty\mihomo-user-`) || strings.HasPrefix(name, `MihomoParty\mihomo-admin-`) {
			found = append(found, `\\.\pipe\`+name)
		}
		if err := windows.FindNextFile(handle, &data); err != nil {
			if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return "", err
			}
			break
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("需要唯一已运行的Mihomo Party用户实例，当前%d个", len(found))
	}
	return found[0], nil
}
