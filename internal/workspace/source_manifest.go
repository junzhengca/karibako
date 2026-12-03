package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
	"github.com/junzhengca/karibako/internal/project"
)

// ReadRefManifest reads the root manifest from the selected commit, without
// checking it out or applying repository filters. Nil data means no manifest.
func ReadRefManifest(repo, ref string) (string, []byte, error) {
	if ref == "" {
		ref = "HEAD"
	}
	prefix, err := hostQuery(repo, "rev-parse", "--show-prefix")
	if err != nil {
		return "", nil, err
	}
	if prefix != "" {
		return "", nil, errors.New("manifest comparison requires the root of the requested Git repository")
	}
	commit, err := hostQuery(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", nil, err
	}
	if !gitformat.ValidOID(commit) {
		return "", nil, errors.New("expected a full Git commit ID from the host")
	}
	const path = "karibako.toml"
	entry, err := hostQuery(repo, "ls-tree", "--full-tree", "-z", commit, "--", path)
	if err != nil || entry == "" {
		return commit, nil, err
	}
	meta, name, _ := strings.Cut(entry, "\t")
	fields := strings.Fields(meta)
	if name != path+"\x00" || len(fields) != 3 || fields[1] != "blob" ||
		(fields[0] != "100644" && fields[0] != "100755") || gitformat.FromOID(fields[2]) != gitformat.FromOID(commit) {
		return commit, nil, fmt.Errorf("%s in the selected commit must be a regular file", path)
	}
	var data bytes.Buffer
	if err := hostGit(repo, []string{"cat-file", "blob", fields[2]}, nil, &quota{&data, project.MaxManifestBytes}); err != nil {
		return commit, nil, fmt.Errorf("read %s from the selected commit (limit %d bytes): %w", path, project.MaxManifestBytes, err)
	}
	if data.Len() == 0 {
		return commit, []byte{}, nil
	}
	return commit, data.Bytes(), nil
}
