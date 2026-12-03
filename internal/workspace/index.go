package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

func indexImportCommit(repo, stage, base string) (string, error) {
	args := []string{"diff", "--cached", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--ignore-submodules=none", "--ita-invisible-in-index"}
	if base != "" {
		args = append(args, base)
		if err := hostGit(stage, []string{"read-tree", base}, nil, io.Discard); err != nil {
			return "", err
		}
	}
	var diff bytes.Buffer
	if err := hostGit(repo, append(args, "--"), nil, &quota{&diff, 16 << 20}); err != nil {
		return "", err
	}

	var remove, update strings.Builder
	for records := diff.String(); records != ""; {
		raw, rest, headerOK := strings.Cut(records, "\x00")
		name, rest, pathOK := strings.Cut(rest, "\x00")
		fields := strings.Fields(strings.TrimPrefix(raw, ":"))
		if !headerOK || !pathOK || name == "" || len(fields) != 5 || !oid.MatchString(fields[3]) {
			return "", errors.New("invalid staged Git diff")
		}
		records = rest
		switch fields[4] {
		case "D":
			fmt.Fprintf(&remove, "0 %s\t%s\x00", fields[3], name)
		case "A", "M", "T":
			fmt.Fprintf(&update, "%s %s\t%s\x00", fields[1], fields[3], name)
		case "U":
			return "", fmt.Errorf("resolve staged conflict in %q before importing the index", name)
		default:
			return "", fmt.Errorf("unsupported Git index change %q", fields[4])
		}
	}
	// Apply deletions before additions so a staged file-to-directory change works
	// even when the source checkout uses a custom diff order.
	changes := io.MultiReader(strings.NewReader(remove.String()), strings.NewReader(update.String()))
	if err := hostGit(stage, []string{"update-index", "-z", "--index-info"}, changes, io.Discard); err != nil {
		return "", err
	}
	return commitImportIndex(stage, base, "Import Git index")
}

func commitImportIndex(stage, base, message string) (string, error) {
	tree, err := hostQuery(stage, "write-tree")
	if err != nil {
		return "", err
	}
	args := []string{"-c", "user.name=Karibako Agent", "-c", "user.email=agent@karibako.local",
		"commit-tree", tree, "-m", message}
	if base != "" {
		original, err := hostQuery(stage, "rev-parse", base+"^{tree}")
		if err != nil {
			return "", err
		}
		if tree == original {
			return base, nil
		}
		args = append(args, "-p", base)
	}
	return hostQuery(stage, args...)
}

func resolveIndexParent(repo string) (string, error) {
	if err := validateImportRoot(repo); err != nil {
		return "", err
	}
	inside, err := hostQuery(repo, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return "", err
	}
	if inside != "true" {
		return "", errors.New("index import requires a Git checkout")
	}
	head, err := hostQuery(repo, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err == nil {
		if !oid.MatchString(head) {
			return "", errors.New("only SHA-1 Git repositories are supported")
		}
		return head, nil
	}
	var gitErr *exec.ExitError
	if !errors.As(err, &gitErr) || gitErr.ExitCode() != 1 {
		return "", err
	}
	format, err := hostQuery(repo, "rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	if format != "sha1" {
		return "", errors.New("only SHA-1 Git repositories are supported")
	}
	return "", nil
}
