//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Orphan is data that an interrupted command left in the data home.
type Orphan struct {
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Reason  string `json:"reason"`
	InUse   bool   `json:"in_use"`
	Removed bool   `json:"removed"`
	Error   string `json:"error,omitempty"`
}

// legacyStagingAge protects create staging from releases that did not name its sandbox.
const legacyStagingAge = 24 * time.Hour

// Repair finds data that interrupted commands left in the home and, when apply
// is set, removes it. It never touches sandbox disks, saved exports, or keys.
// Items guarded by a held sandbox lock are reported as in use and kept.
func (s Store) Repair(apply bool) []Orphan {
	items := []Orphan{}
	add := func(path, reason, lockName string, inUse bool) {
		item := Orphan{Path: path, Reason: reason, InUse: inUse}
		full := filepath.Join(s.Home, path)
		if lockName != "" && !inUse {
			// Hold the sandbox lock so no create or export can start using the item.
			lock, err := fileLock(filepath.Join(s.Home, "locks", lockName+".lock"), true)
			if lockBusy(err) {
				item.InUse = true
				item.Reason += "; sandbox " + lockName + " is busy, so it may still be in use"
			} else if err != nil {
				item.Error = err.Error()
			} else {
				defer lock.Close()
			}
		}
		if size, err := directoryAllocation(full); err == nil {
			item.Bytes = size
		}
		if apply && !item.InUse && item.Error == "" {
			if err := os.RemoveAll(full); err != nil {
				item.Error = err.Error()
			} else {
				item.Removed = true
			}
		}
		items = append(items, item)
	}
	entries := func(dir string) []os.DirEntry {
		list, _ := os.ReadDir(filepath.Join(s.Home, dir))
		return list
	}

	for _, entry := range entries("instances") {
		name, path := entry.Name(), filepath.Join("instances", entry.Name())
		if strings.HasPrefix(name, ".deleting-") {
			add(path, "a destroy was interrupted after it stopped and renamed the sandbox", "", false)
		} else if rest, ok := strings.CutPrefix(name, ".restore-"); ok && ValidName(rest) {
			add(path, "a restore or archive import into sandbox "+rest+" was interrupted before it published the sandbox", rest, false)
		} else if rest, ok := strings.CutPrefix(name, ".prepare-"); ok {
			if i := strings.LastIndex(rest, "-"); i > 0 && ValidName(rest[:i]) {
				add(path, "a create of sandbox "+rest[:i]+" was interrupted before it published the sandbox", rest[:i], false)
			} else if info, err := entry.Info(); err == nil {
				add(path, "an earlier release's create was interrupted before it published the sandbox; kept for a day in case it is still running",
					"", time.Since(info.ModTime()) < legacyStagingAge)
			}
		}
	}
	for _, sandbox := range entries("exports") {
		if !sandbox.IsDir() || !ValidName(sandbox.Name()) {
			continue
		}
		for _, entry := range entries(filepath.Join("exports", sandbox.Name())) {
			if strings.HasPrefix(entry.Name(), ".pending-") {
				add(filepath.Join("exports", sandbox.Name(), entry.Name()),
					"an export of sandbox "+sandbox.Name()+" was interrupted before it saved the generation", sandbox.Name(), false)
			}
		}
	}
	for _, entry := range entries("tmp") {
		// Same rule as the transfer spool: live spools are used only through open handles.
		add(filepath.Join("tmp", entry.Name()), "a transfer spool from an interrupted run", "", false)
	}
	for _, entry := range entries("locks") {
		if !strings.Contains(entry.Name(), ".owner-") || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join("locks", entry.Name())
		busy, err := holdsRunningLock(filepath.Join(s.Home, path))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		// A busy note belongs to a live session; it removes its own note on exit.
		if !busy {
			add(path, "a lock owner note whose command exited", "", false)
		}
	}
	return items
}
