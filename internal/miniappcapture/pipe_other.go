//go:build !windows

package miniappcapture

import (
	"context"
	"errors"
	"net"
)

func pipeDialer(string) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("小程序桌面采集仅支持Windows")
	}
}
func DiscoverPipe() (string, error) { return "", errors.New("小程序桌面采集仅支持Windows") }
