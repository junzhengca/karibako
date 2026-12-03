//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"os"
	"path/filepath"
)

// BootStage observes the supervisor and saved import/setup without using guest SSH.
func (s Store) BootStage(sp Spec) string {
	info, err := s.runtime(sp)
	if errors.Is(err, os.ErrNotExist) {
		return "stopped"
	}
	if err != nil {
		return "supervisor unavailable"
	}
	if callControl(info, "GET", "/bridge") != nil {
		return "waiting for guest bridge"
	}
	if !sp.Imported {
		return "importing workspace"
	}
	dir, _ := s.Dir(sp.Name)
	var setup setupProgress
	if err := readJSON(filepath.Join(dir, "setup.json"), &setup); err == nil &&
		setup.InstanceID == sp.ID && setup.Version == setupProgressVersion && setup.Completed < len(setup.Hooks) {
		if setup.Uncertain {
			return "setup in progress or uncertain"
		}
		return "setup incomplete"
	}
	return "ready"
}

func (s Store) OverlayAllocatedBytes(sp Spec) (int64, error) {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return 0, err
	}
	bytes, _, err := diskFileAllocation(filepath.Join(dir, "disk.qcow2"))
	return bytes, err
}
