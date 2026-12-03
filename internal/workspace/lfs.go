package workspace

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/junzhengca/karibako/internal/lfs"
)

// LFSSource contains the local, verified LFS objects needed by a committed ref.
type LFSSource struct {
	repo, commit, dir, archive string
}

func (s *LFSSource) Close() error { return os.RemoveAll(s.dir) }

func (s *LFSSource) Import(run Remote, guestOS string) (string, error) {
	if s.archive == "" {
		return ImportFor(run, s.repo, s.commit, guestOS)
	}
	head, err := importFor(run, s.repo, s.commit, guestOS, importDeferredCheckout, nil)
	if err != nil {
		return "", err
	}
	archive, err := os.Open(s.archive)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	bridge := "/usr/local/bin/karibako-guestbridge"
	if guestOS == GuestWindows {
		bridge = windowsBridge
	}
	if err := execute(run, []string{bridge, "install-lfs", head}, archive, io.Discard); err != nil {
		return "", err
	}
	got, err := headFor(run, guestOS)
	if err == nil && got != head {
		return "", errors.New("guest imported a different commit")
	}
	return got, err
}

func PrepareLFS(repo, ref string) (_ *LFSSource, err error) {
	prefix, err := hostQuery(repo, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	if prefix != "" {
		return nil, errors.New("LFS import requires the root of the requested Git repository")
	}
	commit, err := hostQuery(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve LFS import ref %q: %w", ref, err)
	}
	if !oid.MatchString(commit) {
		return nil, errors.New("only SHA-1 Git repositories are supported")
	}
	dir, err := os.MkdirTemp("", "karibako-lfs-")
	if err != nil {
		return nil, err
	}
	source := &LFSSource{repo: repo, commit: commit, dir: dir}
	defer func() {
		if err != nil {
			_ = source.Close()
		}
	}()
	objects, err := hostQuery(repo, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(objects, "\n\r") || !filepath.IsAbs(objects) {
		return nil, errors.New("invalid Git object directory")
	}
	if err := hostGit(dir, []string{"init", "-q", "--bare", "--template="}, nil, io.Discard); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(filepath.ToSlash(objects)+"\n"), 0600); err != nil {
		return nil, err
	}
	if err := hostGit(dir, []string{"read-tree", commit}, nil, io.Discard); err != nil {
		return nil, err
	}
	selected, err := lfsPointers(dir, commit)
	if err != nil {
		return nil, err
	}
	if len(selected) == 0 {
		return source, nil
	}
	cache, err := lfsObjectDirectory(repo)
	if err != nil {
		return nil, err
	}
	archive, err := os.CreateTemp(dir, "cache-")
	if err != nil {
		return nil, err
	}
	source.archive = archive.Name()
	if err := errors.Join(writeLFSArchive(archive, cache, selected), archive.Close()); err != nil {
		return nil, err
	}
	return source, nil
}

type lfsFile struct {
	name string
	lfs.Pointer
}

func lfsPointers(dir, commit string) ([]lfsFile, error) {
	var listing bytes.Buffer
	if err := hostGit(dir, []string{"ls-tree", "-r", "-l", "-z", commit}, nil, &quota{&listing, 16 << 20}); err != nil {
		return nil, err
	}
	candidates := map[string]string{}
	var paths strings.Builder
	for record := range strings.SplitSeq(listing.String(), "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 {
			return nil, errors.New("invalid Git tree listing")
		}
		if fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || !oid.MatchString(fields[2]) {
			return nil, fmt.Errorf("invalid Git blob entry for %q", name)
		}
		if size <= lfs.MaxPointer {
			candidates[name] = fields[2]
			paths.WriteString(name)
			paths.WriteByte(0)
		}
	}
	var attrs bytes.Buffer
	if err := hostGit(dir, []string{"check-attr", "--cached", "-z", "--stdin", "filter"}, strings.NewReader(paths.String()), &quota{&attrs, 16 << 20}); err != nil {
		return nil, err
	}
	names := []string{}
	var ids strings.Builder
	for rest := attrs.String(); rest != ""; {
		name, restName, a := strings.Cut(rest, "\x00")
		attr, restAttr, b := strings.Cut(restName, "\x00")
		value, next, c := strings.Cut(restAttr, "\x00")
		if !a || !b || !c || attr != "filter" || candidates[name] == "" {
			return nil, errors.New("invalid Git LFS attribute listing")
		}
		rest = next
		if value == "lfs" {
			names = append(names, name)
			ids.WriteString(candidates[name] + "\n")
		}
	}

	var blobs bytes.Buffer
	if err := hostGit(dir, []string{"cat-file", "--batch"}, strings.NewReader(ids.String()), &quota{&blobs, 16 << 20}); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(&blobs)
	selected := []lfsFile{}
	seen := tree{}
	for _, name := range names {
		line, err := reader.ReadString('\n')
		meta := strings.Fields(line)
		if err != nil || len(meta) != 3 || meta[0] != candidates[name] || meta[1] != "blob" {
			return nil, fmt.Errorf("read Git LFS pointer for %q: invalid Git blob response", name)
		}
		size, err := strconv.Atoi(meta[2])
		if err != nil || size < 0 || size > lfs.MaxPointer {
			return nil, errors.New("invalid Git LFS pointer size")
		}
		data := make([]byte, size+1)
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, err
		}
		if data[size] != '\n' {
			return nil, errors.New("invalid Git blob response terminator")
		}
		if pointer, ok := lfs.Parse(data[:size]); ok {
			if _, err := seen.add(name, false); err != nil {
				return nil, err
			}
			selected = append(selected, lfsFile{name, pointer})
		}
	}
	return selected, nil
}

func lfsObjectDirectory(repo string) (string, error) {
	common, err := hostQuery(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	storage, err := hostQuery(repo, "config", "--path", "--get", "lfs.storage")
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", err
	}
	if storage == "" {
		storage = "lfs"
	}
	if !filepath.IsAbs(storage) {
		storage = filepath.Join(common, storage)
	}
	return filepath.Join(storage, "objects"), nil
}

func writeLFSArchive(out io.Writer, cache string, selected []lfsFile) error {
	tw := tar.NewWriter(&quota{out, maxTransfer})
	root, err := os.OpenRoot(cache)
	if err != nil {
		return fmt.Errorf("LFS file %q requires cached object %s: %w", selected[0].name, selected[0].OID, err)
	}
	defer root.Close()
	saved := map[string]int64{}
	var attrs strings.Builder
	for _, file := range selected {
		size, exists := saved[file.OID]
		switch {
		case exists && size != file.Size:
			return fmt.Errorf("LFS file %q has inconsistent size for object %s", file.name, file.OID)
		case !exists:
			if err := addLFSObject(root, tw, file.Pointer); err != nil {
				return fmt.Errorf("LFS file %q requires cached object %s: %w", file.name, file.OID, err)
			}
			saved[file.OID] = file.Size
		}
		// Quote the root-relative pattern and escape the remaining portable glob character.
		fmt.Fprintf(&attrs, "%s filter=karibako-lfs -text\n", strconv.Quote("/"+strings.ReplaceAll(file.name, "[", "\\[")))
	}
	if err := tw.WriteHeader(&tar.Header{Name: "attributes", Mode: 0600, Size: int64(attrs.Len())}); err != nil {
		return err
	}
	if _, err := io.WriteString(tw, attrs.String()); err != nil {
		return err
	}
	return tw.Close()
}

func addLFSObject(root *os.Root, tw *tar.Writer, pointer lfs.Pointer) error {
	name := pointer.ObjectPath()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != pointer.Size {
		return errors.New("cached object is not a regular file of the expected size")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return errors.New("cached object changed while opening")
	}
	if err := tw.WriteHeader(&tar.Header{Name: "objects/" + name, Mode: 0600, Size: pointer.Size}); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, hash), f, pointer.Size); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != pointer.OID {
		return errors.New("cached object SHA-256 mismatch")
	}
	return nil
}
