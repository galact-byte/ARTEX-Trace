//go:build windows

package portablepg

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// PostgreSQL uses ANSI paths on Windows. A junction gives it an ASCII entry
// point without moving the user's files or requiring symbolic-link privileges.
func postgresPath(path string) (string, func() error, error) {
	ascii := func(s string) bool {
		for _, r := range s {
			if r > 127 {
				return false
			}
		}
		return true
	}
	if ascii(path) {
		return path, func() error { return nil }, nil
	}
	parent := filepath.Dir(path)
	for !ascii(parent) {
		next := filepath.Dir(parent)
		if next == parent {
			return "", nil, fmt.Errorf("无法为数据库路径创建 ASCII 入口: %s", path)
		}
		parent = next
	}
	var base string
	var err error
	for _, candidate := range []string{parent, os.TempDir()} {
		if !ascii(candidate) {
			wide, wideErr := windows.UTF16PtrFromString(candidate)
			if wideErr != nil {
				continue
			}
			short := make([]uint16, 32768)
			count, shortErr := windows.GetShortPathName(wide, &short[0], uint32(len(short)))
			if shortErr != nil || count >= uint32(len(short)) {
				continue
			}
			candidate = windows.UTF16ToString(short[:count])
			if !ascii(candidate) {
				continue
			}
		}
		base, err = os.MkdirTemp(candidate, ".artex-pg-")
		if err == nil {
			break
		}
	}
	if base == "" {
		return "", nil, fmt.Errorf("创建数据库路径入口: %w", err)
	}
	link := filepath.Join(base, "directory")
	cleanup := func() error {
		if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.Remove(base)
	}
	if err := createJunction(link, path); err != nil {
		_ = cleanup()
		return "", nil, fmt.Errorf("创建数据库目录联接: %w", err)
	}
	return link, cleanup, nil
}

func createJunction(link, target string) error {
	if err := os.Mkdir(link, 0700); err != nil {
		return err
	}
	return setJunctionTarget(link, target)
}

func setJunctionTarget(link, target string) error {
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	substitute := `\??\` + target
	if len(target) >= 2 && target[:2] == `\\` {
		substitute = `\??\UNC\` + target[2:]
	}
	units := utf16.Encode([]rune(substitute))
	// MOUNT_POINT_REPARSE_BUFFER contains offsets into two null-terminated
	// UTF-16 names. Only the substitute name is needed; the print name is empty.
	buf := make([]byte, 16+2*(len(units)+2))
	binary.LittleEndian.PutUint32(buf[0:4], windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(buf[4:6], uint16(len(buf)-8))
	binary.LittleEndian.PutUint16(buf[10:12], uint16(2*len(units)))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(2*(len(units)+1)))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(buf[16+2*i:], unit)
	}
	var returned uint32
	return windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &returned, nil)
}
