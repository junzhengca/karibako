//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"
)

type CheckpointInfo struct {
	Name           string
	CreatedAt      time.Time
	SourceName     string
	SourceID       string
	BackingSHA256  string
	AllocatedBytes *int64
	WorkspaceHEAD  string
}

// CheckpointInfo reads the fields understood by this CLI, including from older records.
func (s Store) CheckpointInfo(name string) (CheckpointInfo, error) {
	value := CheckpointInfo{Name: name}
	if !ValidName(name) {
		return value, fmt.Errorf("invalid checkpoint name %q", name)
	}
	dir := filepath.Join(s.Home, "checkpoints", name)
	var metadata struct {
		CreatedAt json.RawMessage `json:"created_at"`
		Source    json.RawMessage `json:"source"`
		Backing   json.RawMessage `json:"backing"`
	}
	if err := readJSON(filepath.Join(dir, "checkpoint.json"), &metadata); err != nil {
		return value, err
	}
	var source struct {
		Name        json.RawMessage `json:"name"`
		ID          json.RawMessage `json:"id"`
		InitialHEAD json.RawMessage `json:"initial_head"`
	}
	var backing struct {
		SHA256 json.RawMessage `json:"sha256"`
	}
	// Inspect understood fields independently so a newer field representation
	// cannot prevent inspecting older fields in the same checkpoint.
	_ = json.Unmarshal(metadata.Source, &source)
	_ = json.Unmarshal(metadata.Backing, &backing)
	_ = json.Unmarshal(metadata.CreatedAt, &value.CreatedAt)
	_ = json.Unmarshal(source.Name, &value.SourceName)
	_ = json.Unmarshal(source.ID, &value.SourceID)
	_ = json.Unmarshal(source.InitialHEAD, &value.WorkspaceHEAD)
	_ = json.Unmarshal(backing.SHA256, &value.BackingSHA256)
	if size, _, err := diskFileAllocation(filepath.Join(dir, "disk.qcow2")); err == nil {
		value.AllocatedBytes = &size
	}
	return value, nil
}
