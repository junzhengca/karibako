package workspace

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/junzhengca/karibako/internal/project"
)

var windowsDevice = regexp.MustCompile(`^(CON|PRN|AUX|NUL|CLOCK\$|CONIN\$|CONOUT\$|(COM|LPT)[0-9¹²³])$`)
var shortAlias = regexp.MustCompile("~[0-9]")

func component(s string) bool {
	if s == "" || len(s) > 240 || !utf8.ValidString(s) || strings.ContainsAny(s, "<>:\"/\\|?*") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.EqualFold(s, ".git") || shortAlias.MatchString(s) {
		return false
	}
	base, _, _ := strings.Cut(s, ".")
	return !windowsDevice.MatchString(strings.ToUpper(strings.TrimRight(base, " "))) && strings.IndexFunc(s, unicode.IsControl) < 0
}

type entry struct {
	name                string
	directory, explicit bool
	sum                 [32]byte
	size                int64
	secret              string
}
type tree map[string]*entry

func (t tree) add(name string, dir bool) (*entry, error) { return t.addWithin(name, dir, maxEntries) }

func (t tree) addWithin(name string, dir bool, limit int) (*entry, error) {
	if len(name) > 1024 {
		return nil, errors.New("path too long")
	}
	parts := strings.Split(name, "/")
	var e *entry
	for i, p := range parts {
		if !component(p) {
			return nil, fmt.Errorf("unsafe path component %q", p)
		}
		n := strings.Join(parts[:i+1], "/")
		k := strings.ToUpper(n)
		last := i == len(parts)-1
		isDir := !last || dir
		e = t[k]
		if e == nil {
			if len(t) >= limit {
				return nil, errors.New("too many files")
			}
			e = &entry{name: n, directory: isDir}
			t[k] = e
		} else if e.name != n || e.directory != isDir || (last && e.explicit) {
			return nil, fmt.Errorf("conflicting path %q", n)
		}
		if last {
			e.explicit = true
		}
	}
	return e, nil
}
func (t tree) digest() string {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		e := t[k]
		fmt.Fprintf(h, "%s%c%t%c%x\n", e.name, 0, e.directory, 0, e.sum)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SnapshotExclusion is a literal root-relative path. A trailing slash selects a directory.
type SnapshotExclusion string

func ParseSnapshotExclusion(value string) (SnapshotExclusion, error) {
	name := strings.TrimSuffix(value, "/")
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return "", fmt.Errorf("invalid snapshot exclusion %q: use a relative path with slash separators", value)
	}
	return SnapshotExclusion(value), nil
}

func snapshotExcluded(name string, dir bool, exclusions []SnapshotExclusion) bool {
	for _, rule := range exclusions {
		if string(rule) == name || (dir && string(rule) == name+"/") {
			return true
		}
	}
	return false
}

// SnapshotFile reports the relative path and byte size of an imported file.
type SnapshotFile struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

// SnapshotFiles measures the same archive as snapshot import without saving
// it or applying the import limits, and reports the files that match a
// built-in secret rule.
func SnapshotFiles(dir string, exclusions ...SnapshotExclusion) ([]SnapshotFile, ImportSize, []SecretFinding, error) {
	var c counter
	entries, err := snapshotTree(dir, &c, project.WorkspaceLimits{TransferMiB: 1 << 30, ExpandedMiB: 1 << 30, Entries: math.MaxInt}, exclusions...)
	if err != nil {
		return nil, ImportSize{}, nil, err
	}
	size := ImportSize{TransferBytes: c.n, Entries: len(entries), snapshot: true}
	files := make([]SnapshotFile, 0, len(entries))
	var findings []SecretFinding
	for _, item := range entries {
		if !item.directory {
			files = append(files, SnapshotFile{Path: item.name, SizeBytes: item.size})
			size.ExpandedBytes += item.size
		}
		if item.secret != "" {
			findings = append(findings, SecretFinding{Path: item.name, Rule: item.secret})
		}
	}
	slices.SortFunc(files, func(a, b SnapshotFile) int {
		return strings.Compare(a.Path, b.Path)
	})
	slices.SortFunc(findings, func(a, b SecretFinding) int {
		return strings.Compare(a.Path, b.Path)
	})
	return files, size, findings, nil
}

// snapshotTree reads ordinary files only and never follows a directory link.
// os.Root also bounds a file open if a host entry is renamed during the walk.
func snapshotTree(dir string, out io.Writer, limits project.WorkspaceLimits, exclusions ...SnapshotExclusion) (tree, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeType != os.ModeDir {
		return nil, errors.New("snapshot root must be an ordinary directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	t := tree{}
	tw := tar.NewWriter(out)
	var size int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if strings.EqualFold(d.Name(), ".git") || snapshotExcluded(name, d.IsDir(), exclusions) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && info.Mode().Type() != fs.ModeDir {
			return fmt.Errorf("unsupported file %q (%s)", name, info.Mode().Type())
		}
		e, err := t.addWithin(name, info.IsDir(), limits.Entries)
		if err != nil {
			return err
		}
		h := tar.Header{Name: name, Mode: 0644}
		if info.IsDir() {
			h.Typeflag = tar.TypeDir
			h.Mode = 0755
			return tw.WriteHeader(&h)
		}
		h.Typeflag = tar.TypeReg
		h.Size = info.Size()
		e.size = h.Size
		if info.Mode()&0111 != 0 {
			h.Mode = 0755
		}
		if h.Size > limits.ExpandedBytes()-size {
			return errors.New("snapshot exceeds size limit")
		}
		size += h.Size
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer f.Close()
		opened, err := f.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(opened, info) {
			return fmt.Errorf("file changed while reading %q", name)
		}
		digest := sha256.New()
		var head headBuffer
		if _, err := io.CopyN(io.MultiWriter(tw, digest, &head), f, h.Size); err != nil {
			return err
		}
		copy(e.sum[:], digest.Sum(nil))
		e.secret = secretRule(name, head.b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, tw.Close()
}

const artifactScript = `set -eu
cd /artifacts
test -z "$(find . ! -type d ! -type f -print | head -c 1)" || { echo 'artifacts must be ordinary files or directories' >&2; exit 1; }
exec tar -cf - .`

// guestTree processes the very same archive for export and destroy checks.
// A missing output directory means hash only. Stage to a bounded seekable file
// first so even a misbehaving guest cannot leave an unread pipe or exhaust RAM.
func guestTree(run Remote, dest string) (tree, error) {
	return guestTreeFor(run, "", dest, GuestLinux)
}

func guestTreeFor(run Remote, stateDir, dest, guestOS string) (tree, error) {
	f, err := spool(stateDir, "artifacts-", 0)
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	var args []string
	if guestOS == GuestWindows {
		args = []string{windowsBridge, "tar-artifacts"}
	} else {
		args = []string{"sh", "-c", artifactScript}
	}
	if err := execute(run, args, nil, &quota{f, maxTransfer}); err != nil {
		if errors.Is(err, errTransferLimit) {
			// The quota check measured disk usage, which sparse files and archive headers can exceed.
			return nil, fmt.Errorf("the %s archive exceeds the %d MiB transfer limit; remove files from it and retry: %w", artifactsDir(guestOS), maxTransfer>>20, err)
		}
		return nil, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}
	return unpackArtifacts(&io.LimitedReader{R: f, N: size}, dest)
}
func unpackArtifacts(r *io.LimitedReader, dest string) (tree, error) {
	tr := tar.NewReader(r)
	t := tree{}
	var total int64
	for {
		before := r.N
		h, err := tr.Next()
		if err == io.EOF {
			// archive/tar accepts EOF without either zero end block. Count
			// them after the last payload, then allow only tar block padding.
			if before-r.N < 1024 || r.N%512 != 0 {
				return nil, errors.New("incomplete artifact archive")
			}
			var block [512]byte
			for r.N > 0 {
				if _, err := io.ReadFull(r, block[:]); err != nil {
					return nil, err
				}
				if block != [512]byte{} {
					return nil, errors.New("unexpected data after artifact archive")
				}
			}
			break
		}
		if err != nil {
			return nil, err
		}
		dir := h.Typeflag == tar.TypeDir
		if !dir && h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("unsupported artifact type for %q", h.Name)
		}
		name := strings.TrimPrefix(h.Name, "./")
		if dir {
			name = strings.TrimSuffix(name, "/")
			if (name == "" || name == ".") && (h.Name == "." || h.Name == "./") {
				continue
			}
		}
		e, err := t.add(name, dir)
		if err != nil {
			return nil, err
		}
		if h.Size > maxExpanded-total {
			return nil, errors.New("artifacts exceed size limit")
		}
		total += h.Size
		var target string
		if dest != "" {
			target = filepath.Join(dest, filepath.FromSlash(name))
			parent := filepath.Dir(target)
			if dir {
				parent = target
			}
			if err := os.MkdirAll(parent, 0700); err != nil {
				return nil, err
			}
		}
		if dir {
			continue
		}
		hash := sha256.New()
		if err := copyArtifact(target, h.Size, hash, tr); err != nil {
			return nil, err
		}
		copy(e.sum[:], hash.Sum(nil))
	}
	return t, nil
}
func copyArtifact(target string, size int64, hash io.Writer, r io.Reader) error {
	if target == "" {
		_, err := io.CopyN(hash, r, size)
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(io.MultiWriter(f, hash), r, size)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Safe top-level directories are created one component at a time beneath the
// user's private state root. Reject an existing link or non-directory.
func subdir(parent, name string) (string, error) {
	if !component(name) || path.Base(name) != name {
		return "", errors.New("invalid storage directory")
	}
	p := filepath.Join(parent, name)
	if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if fi.Mode().Type() != os.ModeDir {
		return "", fmt.Errorf("unsafe storage directory %q", p)
	}
	return p, nil
}
