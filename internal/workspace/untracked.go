package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

func ValidateApprovedPath(name string) error {
	if name == "." || len(name) > 1024 || !fs.ValidPath(name) {
		return fmt.Errorf("invalid approved path %q: use a file relative to the checkout root", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if !component(part) {
			return fmt.Errorf("invalid approved path %q: use a portable checkout-relative path", name)
		}
	}
	return nil
}

type approvedFile struct {
	name string
	file *os.File
	info fs.FileInfo
}

// ApprovedFiles holds regular checkout files opened without following links.
type ApprovedFiles []approvedFile

func (files ApprovedFiles) Close() {
	for _, entry := range files {
		_ = entry.file.Close()
	}
}

// OpenApprovedFiles validates exact untracked paths and pins their handles before boot.
func OpenApprovedFiles(repo string, names []string) (_ ApprovedFiles, err error) {
	if len(names) == 0 {
		return nil, nil
	}
	prefix, err := hostQuery(repo, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	if prefix != "" {
		return nil, errors.New("approved files require the root of the requested Git repository")
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files ApprovedFiles
	defer func() {
		if err != nil {
			files.Close()
		}
	}()
	seen := map[string]bool{}
	remaining := importLimits.ExpandedBytes()
	for _, name := range names {
		if err := ValidateApprovedPath(name); err != nil {
			return nil, err
		}
		key := strings.ToUpper(name)
		if seen[key] {
			return nil, fmt.Errorf("duplicate or conflicting approved path %q", name)
		}
		seen[key] = true
		tracked, err := hostQuery(repo, "ls-files", "-z", "--", ":(literal,icase)"+name)
		if err != nil {
			return nil, err
		}
		if tracked != "" {
			return nil, fmt.Errorf("approved path %q is already tracked", name)
		}
		file, err := openApprovedFile(root, name)
		if err != nil {
			return nil, fmt.Errorf("approve %q: %w", name, err)
		}
		files = append(files, file)
		if file.info.Size() > remaining {
			return nil, errors.New("approved files exceed workspace size limit")
		}
		remaining -= file.info.Size()
	}
	return files, nil
}

func openApprovedFile(root *os.Root, name string) (approvedFile, error) {
	parts := strings.Split(name, "/")
	parent := root
	for _, part := range parts[:len(parts)-1] {
		info, err := parent.Lstat(part)
		if err != nil {
			return approvedFile{}, err
		}
		if info.Mode().Type() != os.ModeDir {
			return approvedFile{}, errors.New("approved paths cannot traverse symlinks or other non-directory entries")
		}
		child, err := parent.OpenRoot(part)
		if err != nil {
			return approvedFile{}, err
		}
		defer child.Close()
		if opened, err := child.Stat("."); err != nil || !os.SameFile(info, opened) {
			return approvedFile{}, errors.New("approved directory changed while opening")
		}
		parent = child
	}
	base := parts[len(parts)-1]
	info, err := parent.Lstat(base)
	if err != nil {
		return approvedFile{}, err
	}
	if !info.Mode().IsRegular() {
		return approvedFile{}, errors.New("approve only regular files")
	}
	file, err := parent.Open(base)
	if err != nil {
		return approvedFile{}, err
	}
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		_ = file.Close()
		return approvedFile{}, errors.New("approved file changed while opening")
	}
	return approvedFile{name: name, file: file, info: info}, nil
}

func (files ApprovedFiles) stage(dir string) error {
	if len(files) == 0 {
		return nil
	}
	var index strings.Builder
	for _, entry := range files {
		if _, err := entry.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		src := &io.LimitedReader{R: entry.file, N: entry.info.Size()}
		var output bytes.Buffer
		if err := hostGit(dir, []string{"hash-object", "-w", "--stdin"}, src, &quota{&output, 128}); err != nil {
			return fmt.Errorf("stage approved file %q: %w", entry.name, err)
		}
		object := strings.TrimSpace(output.String())
		if src.N != 0 || !gitformat.ValidOID(object) {
			return fmt.Errorf("approved file %q could not be staged at its recorded size", entry.name)
		}
		mode := "100644"
		if entry.info.Mode()&0111 != 0 {
			mode = "100755"
		}
		fmt.Fprintf(&index, "%s %s\t%s\x00", mode, object, entry.name)
	}
	return hostGit(dir, []string{"update-index", "-z", "--index-info"}, strings.NewReader(index.String()), io.Discard)
}
