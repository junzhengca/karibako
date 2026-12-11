package workspace

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/junzhengca/karibako/internal/project"
)

// ImportSize is what an import would send, measured on the host before boot.
type ImportSize struct {
	TransferBytes int64 `json:"transfer_bytes"`
	ExpandedBytes int64 `json:"expanded_bytes,omitempty"`
	Entries       int   `json:"entries"`
	snapshot      bool
}

// Check names the first limit the import exceeds. Git imports enforce only
// the transfer limit; snapshots also enforce expanded size and entries.
func (s ImportSize) Check(l project.WorkspaceLimits) error {
	exceeded := func(what, measured string, limit int, key, unit string) error {
		return fmt.Errorf("workspace %s is %s, above the %d%s limit; set [limits] %s in karibako.toml (values above the default also need max_%s in KARIBAKO_HOME/limits.toml)",
			what, measured, limit, unit, key, key)
	}
	mib := func(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }
	switch {
	case s.TransferBytes > l.TransferBytes():
		return exceeded("transfer", mib(s.TransferBytes), l.TransferMiB, "transfer_mib", " MiB")
	case s.snapshot && s.ExpandedBytes > l.ExpandedBytes():
		return exceeded("expanded size", mib(s.ExpandedBytes), l.ExpandedMiB, "expanded_mib", " MiB")
	case s.snapshot && s.Entries > l.Entries:
		return exceeded("entry count", fmt.Sprint(s.Entries), l.Entries, "entries", "-entry")
	}
	return nil
}

// MeasureImport packs the commit that create would import from repo without
// applying the transfer limit. Entries counts its files and directories.
func MeasureImport(repo, ref string, trackedWorktree, index bool, approved ApprovedFiles) (ImportSize, error) {
	mode := importRef
	if trackedWorktree {
		mode = importWorktree
	} else if index {
		mode = importIndex
	}
	tmp, err := os.MkdirTemp("", "karibako-measure-")
	if err != nil {
		return ImportSize{}, err
	}
	defer os.RemoveAll(tmp)
	h, err := importCommit(repo, ref, mode, approved, tmp)
	if err != nil {
		return ImportSize{}, err
	}
	var pack, listing counter
	if err := hostGit(tmp, []string{"pack-objects", "--revs", "--stdout"}, strings.NewReader(h+"\n"), &pack); err != nil {
		return ImportSize{}, err
	}
	if err := hostGit(tmp, []string{"ls-tree", "-r", "-t", "-z", "--name-only", h}, nil, &listing); err != nil {
		return ImportSize{}, err
	}
	return ImportSize{TransferBytes: pack.n, Entries: int(listing.nul)}, nil
}

// counter counts bytes and NUL separators without keeping the data.
type counter struct{ n, nul int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	c.nul += int64(bytes.Count(p, []byte{0}))
	return len(p), nil
}
