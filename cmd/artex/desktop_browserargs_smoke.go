//go:build windows && desktop && desktopsmoke

package main

import (
	"os"
	"strconv"
)

// CDP is available only in explicitly tagged test binaries.
func desktopBrowserArgs() []string {
	port, err := strconv.Atoi(os.Getenv("ARTEX_DESKTOP_TEST_CDP_PORT"))
	if err != nil || port < 1024 || port > 65535 {
		return nil
	}
	return []string{"--remote-debugging-address=127.0.0.1", "--remote-debugging-port=" + strconv.Itoa(port)}
}
