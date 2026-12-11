package workspace

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// BundleSource contains the verified objects of a local Git bundle.
type BundleSource struct {
	dir, commit string
}

func (b *BundleSource) Close() error {
	return os.RemoveAll(b.dir)
}

func (b *BundleSource) Import(run Remote, guestOS string) (string, error) {
	return ImportFor(run, b.dir, b.commit, guestOS)
}

// PrepareBundle verifies prerequisites and the selected ref without needing a checkout.
func PrepareBundle(path, ref string) (*BundleSource, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > importLimits.TransferBytes() {
		return nil, errors.New("Git bundle must be a regular file within the workspace transfer limit")
	}
	input, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	if opened, err := input.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("Git bundle changed while opening")
	}

	dir, err := os.MkdirTemp("", "karibako-bundle-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	bundle, err := os.CreateTemp(dir, "source-*.bundle")
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	if _, err := io.Copy(&quota{bundle, importLimits.TransferBytes()}, input); err != nil {
		return nil, err
	}
	heads, err := hostQuery(dir, "bundle", "list-heads", bundle.Name())
	if err != nil {
		return nil, err
	}
	var tip string
	for line := range strings.SplitSeq(heads, "\n") {
		object, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), " ")
		if ok && name == ref && gitformat.ValidOID(object) {
			tip = object
			break
		}
	}
	if tip == "" {
		return nil, fmt.Errorf("Git bundle does not contain ref %q; use a ref listed by git bundle list-heads", ref)
	}

	format := gitformat.FromOID(tip)
	if err := hostGit(dir, []string{"init", "-q", "--bare", "--template=", "--object-format=" + string(format)}, nil, io.Discard); err != nil {
		return nil, err
	}
	if err := hostGit(dir, []string{"bundle", "verify", bundle.Name()}, nil, io.Discard); err != nil {
		return nil, fmt.Errorf("verify Git bundle: %w", err)
	}

	if err := seekBundlePack(bundle); err != nil {
		return nil, err
	}
	offset, err := bundle.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if err := checkPackWithin(bundle, format, uint64(importLimits.ExpandedBytes())); err != nil {
		return nil, fmt.Errorf("invalid Git bundle pack: %w", err)
	}
	if _, err := bundle.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	if err := hostGit(dir, []string{"index-pack", "--strict", "--threads=1", "--stdin"}, bundle, io.Discard); err != nil {
		return nil, err
	}
	commit, err := hostQuery(dir, "rev-parse", "--verify", tip+"^{commit}")
	if err != nil || gitformat.FromOID(commit) != format {
		return nil, fmt.Errorf("Git bundle ref %q does not resolve to a commit", ref)
	}
	if err := hostGit(dir, []string{"rev-list", "--objects", "--missing=error", commit, "--"}, nil, io.Discard); err != nil {
		return nil, fmt.Errorf("Git bundle is missing objects for ref %q: %w", ref, err)
	}
	keep = true
	return &BundleSource{dir: dir, commit: commit}, nil
}

func seekBundlePack(f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReader(io.LimitReader(f, 1<<20))
	var offset int64
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return errors.New("missing or oversized Git bundle header")
		}
		offset += int64(len(line))
		if line == "\n" {
			_, err := f.Seek(offset, io.SeekStart)
			return err
		}
	}
}
