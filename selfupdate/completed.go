package selfupdate

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Completed transactions belong to the updater, not the user's workspace. Keep
// the newest program backup; never collect an active or unreadable transaction.
func cleanCompleted(p Paths) {
	if _, err := os.Lstat(p.Marker); !os.IsNotExist(err) {
		return
	}
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return
	}
	type completed struct {
		dir      string
		modified int64
	}
	var finished []completed
	candidateDigest, _ := fileSHA256(p.New)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".artex-update-") {
			continue
		}
		dir, err := bundleDirectory(p, marker{Bundle: entry.Name()})
		if err != nil {
			continue
		}
		journal, err := loadJournal(dir)
		if err != nil || (journal.State != "settled" && journal.State != "restored") {
			continue
		}
		for _, file := range journal.Manifest.Files {
			if file.Path == filepath.Base(p.Current) && candidateDigest != "" && strings.EqualFold(file.SHA256, candidateDigest) {
				if os.Remove(p.New) == nil {
					_ = os.Remove(p.Sum)
				}
			}
		}
		info, err := os.Stat(filepath.Join(dir, "journal.json"))
		if err == nil {
			finished = append(finished, completed{dir, info.ModTime().UnixNano()})
		}
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].modified > finished[j].modified })
	if len(finished) > 1 {
		for _, old := range finished[1:] {
			if filepath.Dir(filepath.Clean(old.dir)) == filepath.Clean(p.Dir) {
				_ = os.RemoveAll(old.dir)
			}
		}
	}
}
