package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
)

type recordedPacks struct {
	Version int               `json:"version"`
	Packs   []project.PackPin `json:"packs"`
}

func readRecordedPacks(dir, name string) ([]project.PackPin, error) {
	var record recordedPacks
	if err := readJSON(filepath.Join(dir, "packs.json"), &record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read pack references for %s: %w", name, err)
	}
	if record.Version != 1 {
		return nil, fmt.Errorf("unsupported pack reference version %d for %s", record.Version, name)
	}
	return record.Packs, nil
}

// RecordedPacks returns the pack recipes a sandbox was created with.
func (s Store) RecordedPacks(sp Spec) ([]project.PackPin, error) {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return nil, err
	}
	return readRecordedPacks(dir, sp.Name)
}

func writeRecordedPacks(dir string, pins []project.PackPin) error {
	if len(pins) == 0 {
		return nil
	}
	return writeJSON(filepath.Join(dir, "packs.json"), recordedPacks{Version: 1, Packs: pins})
}

type PackConsumer struct {
	Name  string            `json:"name"`
	ID    string            `json:"id"`
	Packs []project.PackPin `json:"packs"`
}

// PackConsumers reports recorded pins, including packs absent from the cache.
func (s Store) PackConsumers() ([]PackConsumer, error) {
	instances := filepath.Join(s.Home, "instances")
	entries, err := os.ReadDir(instances)
	if err != nil {
		return nil, err
	}
	consumers := []PackConsumer{}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !ValidName(name) {
			continue
		}
		pins, err := readRecordedPacks(filepath.Join(instances, name), name)
		if err != nil {
			return nil, err
		}
		if len(pins) == 0 {
			continue
		}
		sp, err := s.Read(name)
		if err != nil {
			return nil, err
		}
		consumers = append(consumers, PackConsumer{sp.Name, sp.ID, pins})
	}
	return consumers, nil
}
