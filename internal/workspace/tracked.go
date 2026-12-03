package workspace

import (
	"bytes"
	"errors"
	"io"
	"strings"
)

func trackedImportCommit(repo, stage, base string) (string, error) {
	var entries bytes.Buffer
	if err := hostGit(repo, []string{"ls-files", "--stage", "-t", "-z"}, nil, &quota{&entries, 16 << 20}); err != nil {
		return "", err
	}
	var index, skipped strings.Builder
	for record := range strings.SplitSeq(entries.String(), "\x00") {
		if record == "" {
			continue
		}
		_, name, ok := strings.Cut(record, "\t")
		if len(record) < 3 || record[1] != ' ' || !ok || name == "" {
			return "", errors.New("invalid tracked index entry")
		}
		index.WriteString(record[2:])
		index.WriteByte(0)
		if record[0] == 'S' {
			skipped.WriteString(name)
			skipped.WriteByte(0)
		}
	}
	if err := hostGit(stage, []string{"update-index", "-z", "--index-info"}, strings.NewReader(index.String()), io.Discard); err != nil {
		return "", err
	}
	worktree := "--work-tree=" + repo
	if skipped.Len() > 0 {
		// Omitted sparse paths must retain their index content.
		if err := hostGit(stage, []string{worktree, "update-index", "--skip-worktree", "-z", "--stdin"}, strings.NewReader(skipped.String()), io.Discard); err != nil {
			return "", err
		}
	}
	if err := hostGit(stage, []string{worktree, "add", "-u", "--", "."}, nil, io.Discard); err != nil {
		return "", err
	}
	tree, err := hostQuery(stage, "write-tree")
	if err != nil {
		return "", err
	}
	original, err := hostQuery(stage, "rev-parse", base+"^{tree}")
	if err != nil {
		return "", err
	}
	if tree == original {
		return base, nil
	}
	return hostQuery(stage, "-c", "user.name=Karibako Agent", "-c", "user.email=agent@karibako.local",
		"commit-tree", tree, "-p", base, "-m", "Import tracked working tree")
}
