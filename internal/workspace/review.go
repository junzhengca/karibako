package workspace

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func reviewRef(name, head string) string {
	return "refs/karibako/review/" + name + "/" + head
}

// ReviewExport reads the latest commit export using only the bare staging repository.
func ReviewExport(stateDir, name, legacyInitialHEAD string, out io.Writer) error {
	if err := storageOK(stateDir, name); err != nil {
		return err
	}
	stage := filepath.Join(stateDir, "staging.git")
	if err := checkStaging(stage); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no commit export for %s; run karibako export %s --commits", name, name)
		}
		return err
	}
	head, err := hostQuery(stage, "rev-parse", "--verify", "refs/heads/"+name+"^{commit}")
	if err != nil || !oid.MatchString(head) {
		return fmt.Errorf("no commit export for %s; run karibako export %s --commits", name, name)
	}
	initial, err := hostQuery(stage, "rev-parse", "--verify", reviewRef(name, head)+"^{commit}")
	if err != nil && oid.MatchString(legacyInitialHEAD) {
		initial, err = hostQuery(stage, "rev-parse", "--verify", legacyInitialHEAD+"^{commit}")
	}
	if err != nil || !oid.MatchString(initial) {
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

func writeCommitDiff(stage, initial, head string, out io.Writer) error {
	return hostGit(stage, []string{"--no-pager", "diff", "--no-ext-diff", "--no-textconv", "--color=never", initial, head, "--"}, nil, out)
}
