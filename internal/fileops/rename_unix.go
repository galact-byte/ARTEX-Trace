//go:build !windows

package fileops

import "os"

func Rename(source, destination string) error { return os.Rename(source, destination) }

func SyncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
