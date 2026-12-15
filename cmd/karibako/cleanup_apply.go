//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type cleanupResult struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Removed bool   `json:"removed"`
	Reason  string `json:"reason,omitempty"`
}

func cleanupApply(ctx context.Context, s vm.Store, path string, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	selected, err := readCleanupSelection(f)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}

	results := make([]cleanupResult, 0, len(selected.Sandboxes))
	for _, candidate := range selected.Sandboxes {
		result := cleanupResult{Name: candidate.Name, ID: candidate.ID}
		if err := applyCleanupCandidate(ctx, s, candidate); err != nil {
			result.Reason = err.Error()
		} else {
			result.Removed = true
		}
		results = append(results, result)
	}
	return printJSON(out, results)
}

func readCleanupSelection(in io.Reader) (cleanupSelection, error) {
	var document struct {
		cleanupSelection
		SchemaVersion *int `json:"schema_version"` // absent in previews saved before the JSON contract
	}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&document); err != nil {
		return document.cleanupSelection, fmt.Errorf("read cleanup selection: %w", err)
	}
	selection := document.cleanupSelection
	if document.SchemaVersion != nil && *document.SchemaVersion != jsonSchemaVersion {
		return selection, fmt.Errorf("unsupported cleanup selection schema_version %d", *document.SchemaVersion)
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return selection, errors.New("cleanup selection contains trailing data")
	}
	if selection.Version != cleanupSelectionVersion {
		return selection, fmt.Errorf("unsupported cleanup selection version %d", selection.Version)
	}
	if selection.Sandboxes == nil {
		return selection, errors.New("cleanup selection is missing sandbox list")
	}
	seen := map[string]bool{}
	for _, candidate := range selection.Sandboxes {
		if !vm.ValidName(candidate.Name) || seen[candidate.Name] {
			return selection, fmt.Errorf("invalid or duplicate sandbox name %q", candidate.Name)
		}
		seen[candidate.Name] = true
		rawID, err := hex.DecodeString(candidate.ID)
		if err != nil || len(rawID) != 16 || candidate.ID != strings.ToLower(candidate.ID) {
			return selection, fmt.Errorf("invalid instance ID for %s", candidate.Name)
		}
		if candidate.OverlayUpdatedAt.IsZero() {
			return selection, fmt.Errorf("missing overlay timestamp for %s", candidate.Name)
		}
	}
	return selection, nil
}

func applyCleanupCandidate(ctx context.Context, s vm.Store, candidate cleanupCandidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lock, err := s.Lock(candidate.Name)
	if err != nil {
		return err
	}
	defer lock.Close()
	sp, err := s.Read(candidate.Name)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("selected sandbox no longer exists")
	}
	if err != nil {
		return err
	}
	if sp.ID != candidate.ID {
		return errors.New("sandbox name now belongs to a different instance")
	}
	_, updated, err := s.StoppedOverlay(sp)
	if errors.Is(err, vm.ErrSandboxRunning) {
		// A killed apply leaves its guest check running, so name the way back.
		return fmt.Errorf("%w; it was kept, so to remove it run `karibako stop %s` and preview again", err, sp.Name)
	}
	if err != nil {
		return err
	}
	if !updated.Equal(candidate.OverlayUpdatedAt) {
		return errors.New("sandbox disk changed since preview")
	}
	if err := guardDestroy(ctx, s, sp); err != nil {
		if stopErr := halt(context.Background(), s, sp, false); stopErr != nil {
			return errors.Join(err, fmt.Errorf("restore stopped sandbox: %w", stopErr))
		}
		return err
	}
	if err := halt(context.Background(), s, sp, false); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Remove(sp)
}

func guardDestroy(ctx context.Context, s vm.Store, sp vm.Spec) error {
	if !sp.Imported {
		return errors.New("workspace state unknown; inspect the VM or explicitly discard")
	}
	if err := boot(ctx, s, sp); err != nil {
		return err
	}
	dirty, err := workspace.DirtyFor(remote(ctx, s, sp), s.Home, sp.Name, sp.InitialHEAD, sp.EffectiveGuestOS(), sp.WorkspacePaths...)
	if err != nil {
		return err
	}
	if dirty {
		return clierr.With(errors.New("unexported work; commit and export, or explicitly use --discard"), clierr.DirtyDestroy)
	}
	return nil
}
