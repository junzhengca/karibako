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
		var record recordedPacks
		err := readJSON(filepath.Join(instances, name, "packs.json"), &record)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read pack references for %s: %w", name, err)
		}
		if record.Version != 1 {
			return nil, fmt.Errorf("unsupported pack reference version %d for %s", record.Version, name)
		}
		sp, err := s.Read(name)
		if err != nil {
			return nil, err
		}
		consumers = append(consumers, PackConsumer{sp.Name, sp.ID, record.Packs})
	}
	return consumers, nil
}
