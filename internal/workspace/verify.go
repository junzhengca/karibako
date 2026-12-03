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
	_, err := readVerifiedExport(stateDir, name, generation)
	return err
}

func readVerifiedExport(stateDir, name, generation string) (receipt, error) {
	if err := storageOK(stateDir, name); err != nil {
		return receipt{}, err
	}
	digest, err := hex.DecodeString(generation)
	if err != nil || len(digest) != sha256.Size || strings.ToLower(generation) != generation {
		return receipt{}, errors.New("expected a 64-character lowercase export generation SHA-256")
	}
	dir := stateDir
	for _, component := range []string{"exports", name} {
		dir = filepath.Join(dir, component)
		info, err := os.Lstat(dir)
		if err != nil {
			return receipt{}, fmt.Errorf("export directory: %w", err)
		}
		if info.Mode().Type() != os.ModeDir {
			return receipt{}, fmt.Errorf("unsafe export directory %s", dir)
		}
	}
	dir = filepath.Join(dir, generation)
	saved, err := readReceipt(dir)
	if err != nil {
		return receipt{}, fmt.Errorf("receipt: %w", err)
	}
	if saved.Head == "" && (len(saved.Refs) != 0 || saved.Artifacts == "") {
		return receipt{}, errors.New("receipt does not describe a valid export")
	}
	if saved.Artifacts != "" {
		if err := verifyArtifacts(dir, saved.Artifacts); err != nil {
			return receipt{}, fmt.Errorf("artifacts: %w", err)
		}
	}
	if saved.Head != "" {
		if err := verifyCommits(stateDir, name, generation, saved); err != nil {
			return receipt{}, fmt.Errorf("Git objects and refs: %w", err)
		}
	}
	return saved, nil
}
