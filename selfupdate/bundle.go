package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/fileops"
)

const helperEnv = "ARTEX_UPDATE_HELPER"

type bundleChange struct {
	Name   string `json:"name"`
	HadOld bool   `json:"had_old"`
}
type bundleJournal struct {
	Manifest packageManifest `json:"manifest"`
	Changes  []bundleChange  `json:"changes"`
	State    string          `json:"state"`
}

func bundleDirectory(p Paths, m marker) (string, error) {
	if filepath.Base(m.Bundle) != m.Bundle || !strings.HasPrefix(m.Bundle, ".artex-update-") {
		return "", fmt.Errorf("无效的更新事务目录")
	}
	dir := filepath.Join(p.Dir, m.Bundle)
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("更新事务目录不是独立目录")
	}
	return dir, nil
}

func saveJournal(dir string, j bundleJournal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return atomicUpdateFile(filepath.Join(dir, "journal.json"), data)
}
func atomicUpdateFile(name string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".update-state-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := fileops.Rename(temp, name); err != nil {
		return err
	}
	return fileops.SyncDir(filepath.Dir(name))
}
func loadJournal(dir string) (bundleJournal, error) {
	var j bundleJournal
	b, err := os.ReadFile(filepath.Join(dir, "journal.json"))
	if err != nil {
		return j, err
	}
	if len(b) > 4*maxManifestSize {
		return j, fmt.Errorf("更新事务日志过大")
	}
	err = json.Unmarshal(b, &j)
	return j, err
}

// Reject symlinks even when they resolve inside the installation: a linked skills
// directory can be user data, not a program-owned resource.
func checkInstallPath(root, name string) error {
	if !managedPath(name) {
		return fmt.Errorf("拒绝更新用户文件 %s", name)
	}
	current := root
	for _, part := range strings.Split(filepath.FromSlash(name), string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("拒绝覆盖符号链接 %s", name)
		}
	}
	return nil
}

func installBundle(p Paths, dir string, j *bundleJournal) error {
	// Recheck both the downloaded files and local resource edits after shutdown.
	if err := validateExistingFiles(p, j.Manifest); err != nil {
		return err
	}
	for _, f := range j.Manifest.Files {
		digest, err := fileSHA256(filepath.Join(dir, "new", filepath.FromSlash(f.Path)))
		if err != nil || !strings.EqualFold(digest, f.SHA256) {
			return fmt.Errorf("暂存文件已改变: %s", f.Path)
		}
		if err := checkInstallPath(p.Dir, f.Path); err != nil {
			return err
		}
	}
	j.State = "applying"
	if err := saveJournal(dir, *j); err != nil {
		return err
	}
	for _, f := range j.Manifest.Files {
		target := filepath.Join(p.Dir, filepath.FromSlash(f.Path))
		backup := filepath.Join(dir, "old", filepath.FromSlash(f.Path))
		_, err := os.Stat(target)
		hadOld := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		// Record intent before either rename. Recovery infers how far a rename got
		// from the old/new file presence; it is safe after a process interruption.
		j.Changes = append(j.Changes, bundleChange{Name: f.Path, HadOld: hadOld})
		if err := saveJournal(dir, *j); err != nil {
			return err
		}
		if hadOld {
			if err := os.Rename(target, backup); err != nil {
				return err
			}
		}
		if err := os.Rename(filepath.Join(dir, "new", filepath.FromSlash(f.Path)), target); err != nil {
			return err
		}
	}
	j.State = "pending"
	return saveJournal(dir, *j)
}

func restoreBundle(p Paths, dir string, j *bundleJournal) error {
	for i := len(j.Changes) - 1; i >= 0; i-- {
		change := j.Changes[i]
		if err := checkInstallPath(p.Dir, change.Name); err != nil {
			return err
		}
		target := filepath.Join(p.Dir, filepath.FromSlash(change.Name))
		backup := filepath.Join(dir, "old", filepath.FromSlash(change.Name))
		if change.HadOld {
			if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := os.Rename(backup, target); err != nil {
				return err
			}
		} else {
			// Missing staged source means this newly introduced file was installed.
			if _, err := os.Stat(filepath.Join(dir, "new", filepath.FromSlash(change.Name))); errors.Is(err, os.ErrNotExist) {
				if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	j.State = "restored"
	return saveJournal(dir, *j)
}

// HasBundle reports whether restart must be handed to the transactional helper.
func HasBundle() bool {
	p, err := ResolvePaths()
	if err != nil {
		return false
	}
	m, ok := readMarker(p.Marker)
	return ok && m.Bundle != ""
}

// RestartAfterShutdown runs only after HTTP/workers and the portable database
// have all closed successfully. The helper waits for the actual parent process
// exit, so Windows runtime handles and desktop single-instance locks are released.
func RestartAfterShutdown() error {
	p, err := ResolvePaths()
	if err != nil {
		return err
	}
	m, ok := readMarker(p.Marker)
	if !ok || m.Bundle == "" {
		return fmt.Errorf("没有可安装的更新事务")
	}
	if _, err := bundleDirectory(p, m); err != nil {
		return err
	}
	if err := verifyStaged(p); err != nil {
		return err
	}
	cmd := exec.Command(p.New, os.Args[1:]...)
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cmd.Env = append(os.Environ(), helperEnv+"="+p.Current, "ARTEX_UPDATE_PARENT="+strconv.Itoa(os.Getpid()), "ARTEX_UPDATE_CWD="+cwd)
	cmd.Dir = cwd
	return cmd.Start()
}

// RunHelper is checked before flag parsing or any database access. No command or
// path comes from an HTTP request; the executable must be the verified sibling
// of the fixed artex installation.
func RunHelper() (bool, int) {
	if os.Getenv(smokeEnv) != "" {
		return false, 0
	}
	current := os.Getenv(helperEnv)
	if current == "" {
		return false, 0
	}
	executable, err := os.Executable()
	if err != nil {
		return true, 1
	}
	expected := "artex"
	if strings.HasSuffix(strings.ToLower(executable), ".exe") {
		expected += ".exe"
	}
	if filepath.Base(current) != expected || filepath.Dir(current) != filepath.Dir(executable) {
		return true, 1
	}
	ext := filepath.Ext(current)
	stem := strings.TrimSuffix(current, ext)
	p := Paths{Dir: filepath.Dir(current), Current: current, New: stem + ".new" + ext, Sum: stem + ".new" + ext + ".sha256", Old: stem + ".old" + ext, Marker: stem + ".upgrade.json"}
	if executable != p.New {
		return true, 1
	}
	m, ok := readMarker(p.Marker)
	if !ok {
		return true, 1
	}
	dir, err := bundleDirectory(p, m)
	if err != nil {
		return true, 1
	}
	j, err := loadJournal(dir)
	if err != nil || (j.State != "staged" && j.State != "applying") {
		return true, 1
	}
	pid, err := strconv.Atoi(os.Getenv("ARTEX_UPDATE_PARENT"))
	if err != nil || pid <= 0 {
		return true, 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := waitParentExit(ctx, pid); err != nil {
		return true, 1
	}
	if err := verifyStaged(p); err != nil {
		return true, 1
	}
	if j.State == "applying" {
		if restoreBundle(p, dir, &j) != nil {
			return true, 1
		}
		_ = os.Remove(p.Marker)
		if startUpdated(p.Current) != nil {
			return true, 1
		}
		return true, 0
	}
	if err := installBundle(p, dir, &j); err != nil {
		if restoreBundle(p, dir, &j) != nil {
			return true, 1
		}
		_ = os.Remove(p.Marker)
		if startUpdated(p.Current) == nil {
			return true, 0
		}
		return true, 1
	}
	child, err := newUpdatedCommand(p.Current)
	if err != nil {
		if restoreBundle(p, dir, &j) != nil {
			return true, 1
		}
		_ = os.Remove(p.Marker)
		_ = startUpdated(p.Current)
		return true, 1
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			if _, err := os.Stat(p.Marker); errors.Is(err, os.ErrNotExist) {
				return true, 0
			}
			if err := restoreBundle(p, dir, &j); err != nil {
				return true, 1
			}
			_ = os.Remove(p.Marker)
			if startUpdated(p.Current) != nil {
				return true, 1
			}
			return true, 0
		case <-tick.C:
			if _, err := os.Stat(p.Marker); errors.Is(err, os.ErrNotExist) {
				j.State = "settled"
				_ = saveJournal(dir, j)
				return true, 0
			}
		case <-timer.C:
			// Never terminate a live program/database to force a rollback on a timer.
			return true, 1
		}
	}
}
func newUpdatedCommand(executable string) (*exec.Cmd, error) {
	cmd := exec.Command(executable, os.Args[1:]...)
	cmd.Dir = os.Getenv("ARTEX_UPDATE_CWD")
	if cmd.Dir == "" {
		cmd.Dir = filepath.Dir(executable)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, helperEnv+"=") && !strings.HasPrefix(e, "ARTEX_UPDATE_PARENT=") && !strings.HasPrefix(e, "ARTEX_UPDATE_CWD=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	return cmd, cmd.Start()
}
func startUpdated(executable string) error { _, err := newUpdatedCommand(executable); return err }
