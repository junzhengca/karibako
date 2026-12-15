package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/junzhengca/karibako/internal/gitformat"
)

func reviewRef(name, head string) string {
	return "refs/karibako/review/" + name + "/" + head
}

// ReviewExport reads the latest commit export using only the bare staging repository.
func ReviewExport(stateDir, name, legacyInitialHEAD string, out io.Writer) error {
	if err := storageOK(stateDir, name); err != nil {
		return err
	}
	stage, head, err := latestReviewStage(stateDir, name)
	if err != nil {
		return err
	}
	return writeReview(stage, name, head, legacyInitialHEAD, out)
}

// ReviewGeneration is ReviewExport for one saved generation instead of the latest commit export.
func ReviewGeneration(stateDir, name, generation, legacyInitialHEAD string, out io.Writer) error {
	saved, err := ReadExportGeneration(stateDir, name, generation)
	if err != nil {
		return err
	}
	if !saved.Commits {
		return errors.New("export generation contains no commit")
	}
	stage := stagingPath(stateDir, gitformat.FromOID(saved.Head))
	if err := checkStagingFormat(stage, gitformat.FromOID(saved.Head)); err != nil {
		return err
	}
	return writeReview(stage, name, saved.Head, legacyInitialHEAD, out)
}

func writeReview(stage, name, head, legacyInitialHEAD string, out io.Writer) error {
	initial, err := hostQuery(stage, "rev-parse", "--verify", reviewRef(name, head)+"^{commit}")
	if err != nil && gitformat.FromOID(legacyInitialHEAD) == gitformat.FromOID(head) {
		initial, err = hostQuery(stage, "rev-parse", "--verify", legacyInitialHEAD+"^{commit}")
	}
	if err != nil || gitformat.FromOID(initial) != gitformat.FromOID(head) {
		return fmt.Errorf("imported revision unavailable for %s; re-export commits from the original sandbox if it still exists", name)
	}
	if _, err := fmt.Fprintln(out, "Commits"); err != nil {
		return err
	}
	if err := hostGit(stage, []string{"--no-pager", "log", "--oneline", "--no-decorate", initial + ".." + head, "--"}, nil, out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "\nDiff"); err != nil {
		return err
	}
	return writeCommitDiff(stage, initial, head, out)
}

func latestReviewStage(stateDir, name string) (stage, head string, err error) {
	ref := "refs/heads/" + name
	var newest time.Time
	var firstFailure error
	for _, format := range []gitformat.Format{gitformat.SHA1, gitformat.SHA256} {
		candidate := stagingPath(stateDir, format)
		if err := checkStagingFormat(candidate, format); err != nil {
			if !os.IsNotExist(err) && firstFailure == nil {
				firstFailure = err
			}
			continue
		}
		oid, err := hostQuery(candidate, "rev-parse", "--verify", ref+"^{commit}")
		if err != nil || gitformat.FromOID(oid) != format {
			continue
		}
		var modified time.Time
		for _, path := range []string{ref, "packed-refs"} {
			if info, err := os.Stat(filepath.Join(candidate, filepath.FromSlash(path))); err == nil {
				modified = info.ModTime()
				break
			}
		}
		if stage == "" || modified.After(newest) {
			stage, head, newest = candidate, oid, modified
		}
	}
	if stage != "" {
		return stage, head, nil
	}
	if firstFailure != nil {
		return "", "", firstFailure
	}
	return "", "", fmt.Errorf("no commit export for %s; run karibako export %s --commits", name, name)
}

func writeCommitDiff(stage, initial, head string, out io.Writer) error {
	return hostGit(stage, []string{"--no-pager", "diff", "--no-ext-diff", "--no-textconv", "--color=never", initial, head, "--"}, nil, out)
}
