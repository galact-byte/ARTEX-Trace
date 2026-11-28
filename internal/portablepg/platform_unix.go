//go:build linux || darwin

package portablepg

import (
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

const bootstrapEncoding = "UTF8"
const socketOptions = " -c unix_socket_directories=''"

func executableName(name string) string { return name }

func lockDirectory(lock *os.File) error {
	return unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func configureCommand(command *exec.Cmd) {}

func reportedPath(actual string) (string, error) { return actual, nil }

func postgresPath(path string) (string, func() error, error) {
	return path, func() error { return nil }, nil
}
