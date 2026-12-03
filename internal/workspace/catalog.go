package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// ExportGeneration describes the content recorded in a saved export receipt.
type ExportGeneration struct {
	ID           string           `json:"id"`
	InstanceID   string           `json:"instance_id"`
	Head         string           `json:"head,omitempty"`
	Commits      bool             `json:"commits"`
	Artifacts    bool             `json:"artifacts"`
	ObjectFormat gitformat.Format `json:"object_format,omitempty"`
}

// ReadExportGeneration returns the verified receipt identity without scanning sibling generations.
func ReadExportGeneration(stateDir, name, generation string) (ExportGeneration, error) {
	if digest, err := hex.DecodeString(generation); err != nil || len(digest) != sha256.Size || strings.ToLower(generation) != generation {
		return ExportGeneration{}, errors.New("expected a 64-character lowercase export generation SHA-256")
	}
	dir, err := existingExportParent(stateDir, name)
	if err != nil {
		return ExportGeneration{}, err
	}
	saved, err := readReceipt(filepath.Join(dir, generation))
	if err != nil {
		return ExportGeneration{}, err
	}
	return ExportGeneration{ID: generation, InstanceID: saved.InstanceID, Head: saved.Head, Commits: saved.Head != "", Artifacts: saved.Artifacts != "", ObjectFormat: saved.ObjectFormat}, nil
}

func existingExportParent(stateDir, name string) (string, error) {
	if err := storageOK(stateDir, name); err != nil {
		return "", err
	}
	dir := stateDir
	for _, part := range []string{"exports", name} {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if info.Mode().Type() != os.ModeDir {
			return "", fmt.Errorf("unsafe export directory %s", dir)
		}
	}
	return dir, nil
}

// ListExports reads immutable receipts without requiring a live sandbox.
func ListExports(stateDir, name string) ([]ExportGeneration, error) {
	return ListExportsForInstance(stateDir, name, "")
}

// ListExportsForInstance selects receipts with the recorded immutable ID. An
// empty ID includes all generations, including unattributed legacy receipts.
func ListExportsForInstance(stateDir, name, instanceID string) ([]ExportGeneration, error) {
	if instanceID != "" && !exportInstanceID.MatchString(instanceID) {
		return nil, errors.New("expected a 32-character lowercase instance ID")
	}
	rows := []ExportGeneration{}
	dir, err := existingExportParent(stateDir, name)
	if errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id := entry.Name()
		if len(id) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		saved, err := readReceipt(filepath.Join(dir, id))
		if err != nil {
			return nil, fmt.Errorf("read export %s: %w", id, err)
		}
		if instanceID != "" && instanceID != saved.InstanceID {
			continue
		}
		origin := saved.InstanceID
		if origin == "" {
			origin = "unattributed"
		}
		rows = append(rows, ExportGeneration{
			ID: id, InstanceID: origin, Head: saved.Head, Commits: saved.Head != "", Artifacts: saved.Artifacts != "", ObjectFormat: saved.ObjectFormat,
		})
	}
	return rows, nil
}
