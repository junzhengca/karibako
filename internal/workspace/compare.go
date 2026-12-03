package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// ExportRef selects one immutable export receipt by sandbox name and digest.
type ExportRef struct {
	Name, Generation string
}

// ExportImportCommit verifies the pinned original Git input for an export.
func ExportImportCommit(stateDir string, ref ExportRef) (string, error) {
	saved, err := comparisonReceipt(stateDir, ref)
	return saved.InitialHEAD, err
}

// CompareExports shows both patches and their path overlap against the recorded import.
func CompareExports(stateDir string, left, right ExportRef, out io.Writer) error {
	a, err := comparisonReceipt(stateDir, left)
	if err != nil {
		return err
	}
	b, err := comparisonReceipt(stateDir, right)
	if err != nil {
		return err
	}
	if a.InitialHEAD != b.InitialHEAD {
		return fmt.Errorf("exports have different recorded inputs (%s and %s); comparison requires a common input", a.InitialHEAD, b.InitialHEAD)
	}
	base := a.InitialHEAD
	stage := stagingPath(stateDir, gitformat.FromOID(base))
	for _, side := range []struct {
		label string
		head  string
	}{{"left", a.Head}, {"right", b.Head}} {
		if err := hostGit(stage, []string{"merge-base", "--is-ancestor", base, side.head}, nil, io.Discard); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 1 {
				return fmt.Errorf("%s export history is disjoint from the recorded input %s", side.label, base)
			}
			return fmt.Errorf("check %s export ancestry: %w", side.label, err)
		}
	}
	leftPaths, err := changedExportPaths(stage, base, a.Head)
	if err != nil {
		return err
	}
	rightPaths, err := changedExportPaths(stage, base, b.Head)
	if err != nil {
		return err
	}
	var overlap []string
	for path := range leftPaths {
		if rightPaths[path] {
			overlap = append(overlap, path)
		}
	}
	slices.Sort(overlap)
	if _, err := fmt.Fprintf(out, "Common input %s\n\nLeft %s/%s\n", base, left.Name, left.Generation); err != nil {
		return err
	}
	if err := writeCommitDiff(stage, base, a.Head, out); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "\nRight %s/%s\n", right.Name, right.Generation); err != nil {
		return err
	}
	if err := writeCommitDiff(stage, base, b.Head, out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "\nOverlapping paths:"); err != nil {
		return err
	}
	if len(overlap) == 0 {
		_, err := fmt.Fprintln(out, "  (none)")
		return err
	}
	for _, path := range overlap {
		if _, err := fmt.Fprintf(out, "  %q\n", path); err != nil {
			return err
		}
	}
	return nil
}

func comparisonReceipt(stateDir string, ref ExportRef) (receipt, error) {
	generation := ref.Generation
	digest, err := hex.DecodeString(generation)
	if err != nil || len(digest) != sha256.Size || strings.ToLower(generation) != generation {
		return receipt{}, errors.New("expected a 64-character lowercase export generation SHA-256")
	}
	parent, err := existingExportParent(stateDir, ref.Name)
	if err != nil {
		return receipt{}, err
	}
	saved, err := readReceipt(filepath.Join(parent, generation))
	if err != nil {
		return receipt{}, fmt.Errorf("read export %s/%s: %w", ref.Name, ref.Generation, err)
	}
	if !gitformat.ValidOID(saved.Head) {
		return receipt{}, fmt.Errorf("export %s/%s does not contain a commit", ref.Name, ref.Generation)
	}
	if !gitformat.ValidOID(saved.InitialHEAD) {
		return receipt{}, fmt.Errorf("export %s/%s has no recorded input; re-export commits from the original sandbox", ref.Name, ref.Generation)
	}
	if err := verifyCommits(stateDir, ref.Name, ref.Generation, saved); err != nil {
		return receipt{}, fmt.Errorf("verify export %s/%s: %w", ref.Name, ref.Generation, err)
	}
	return saved, nil
}

func changedExportPaths(stage, base, head string) (map[string]bool, error) {
	var listing bytes.Buffer
	if err := hostGit(stage, []string{"--no-pager", "diff", "--name-only", "-z", "--no-ext-diff", "--no-textconv", "--no-renames", base, head, "--"}, nil, &quota{&listing, 16 << 20}); err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for path := range strings.SplitSeq(listing.String(), "\x00") {
		if path != "" {
			paths[path] = true
		}
	}
	return paths, nil
}
