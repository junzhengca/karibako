package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// VerifyExport checks a saved generation using only local export and staging data.
func VerifyExport(stateDir, name, generation string) error {
	if err := storageOK(stateDir, name); err != nil {
		return err
	}
	digest, err := hex.DecodeString(generation)
	if err != nil || len(digest) != sha256.Size || strings.ToLower(generation) != generation {
		return errors.New("expected a 64-character lowercase export generation SHA-256")
	}
	dir := stateDir
	for _, component := range []string{"exports", name} {
		dir = filepath.Join(dir, component)
		info, err := os.Lstat(dir)
		if err != nil {
			return fmt.Errorf("export directory: %w", err)
		}
		if info.Mode().Type() != os.ModeDir {
			return fmt.Errorf("unsafe export directory %s", dir)
		}
	}
	dir = filepath.Join(dir, generation)
	saved, err := readReceipt(dir)
	if err != nil {
		return fmt.Errorf("receipt: %w", err)
	}
	if saved.Head == "" && (len(saved.Refs) != 0 || saved.Artifacts == "") {
		return errors.New("receipt does not describe a valid export")
	}
	if saved.Artifacts != "" {
		if err := verifyArtifacts(dir, saved.Artifacts); err != nil {
			return fmt.Errorf("artifacts: %w", err)
		}
	}
	if saved.Head != "" {
		if err := verifyCommits(stateDir, name, generation, saved); err != nil {
			return fmt.Errorf("Git objects and refs: %w", err)
		}
	}
	return nil
}
