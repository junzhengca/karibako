package workspace

import (
	"archive/tar"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/junzhengca/karibako/internal/project"
)

const installPackArchive = `set -eu
umask 022
home='/home/agent'
base="$home/.local/share/karibako"
for dir in "$home/.local" "$home/.local/share" "$base"; do
    test ! -L "$dir"
    mkdir -p "$dir"
done
if [ -e "$base/packs" ] || [ -L "$base/packs" ]; then
    echo 'guest pack directory already exists' >&2
    exit 1
fi
stage=$(mktemp -d "$base/.packs-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
tar -xpf - -C "$stage"
mv -T "$stage" "$base/packs"`

// InstallPackFiles builds and verifies the whole archive before opening a guest
// stream. The unprivileged agent publishes files only after extraction succeeds.
func InstallPackFiles(run Remote, files []project.File) error {
	return InstallPackFilesFor(run, "", files, GuestLinux)
}

func InstallPackFilesFor(run Remote, stateDir string, files []project.File, guestOS string) error {
	if len(files) == 0 {
		return nil
	}
	if len(files) > project.MaxPackFiles {
		return fmt.Errorf("packs exceed %d files", project.MaxPackFiles)
	}
	need := int64(1024) // tar end blocks
	for _, file := range files {
		if info, err := os.Stat(file.Source); err == nil {
			need += info.Size() + 1024 // header and padding
		}
	}
	archive, err := spool(stateDir, "packs-", need)
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	tw := tar.NewWriter(archive)
	names := tree{}
	remaining := project.MaxPackBytes
	for _, file := range files {
		if _, err := names.add(file.Target, false); err != nil {
			return err
		}
		size, err := addPackFile(tw, file, remaining)
		if err != nil {
			return fmt.Errorf("pack file %q: %w", file.Target, err)
		}
		remaining -= size
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var args []string
	if guestOS == GuestWindows {
		args = []string{windowsBridge, "install-packs"}
	} else {
		args = []string{"sh", "-c", installPackArchive}
	}
	return execute(run, args, archive, io.Discard)
}

// CheckPackFiles verifies the same inputs as a transfer without writing an archive.
func CheckPackFiles(files []project.File) error {
	var problems []error
	names := tree{}
	remaining := project.MaxPackBytes
	for _, file := range files {
		_, treeErr := names.add(file.Target, false)
		size, fileErr := addPackFile(nil, file, remaining)
		if err := errors.Join(treeErr, fileErr); err != nil {
			problems = append(problems, fmt.Errorf("pack file %q (expected SHA-256 %s): %w", file.Target, file.SHA256, err))
		}
		remaining -= size
	}
	return errors.Join(problems...)
}

func addPackFile(tw *tar.Writer, file project.File, remaining int64) (int64, error) {
	src, err := file.OpenSource()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return 0, err
	}
	size := info.Size()
	if size > remaining {
		return 0, errors.New("pack files exceed 128 MiB")
	}
	h := sha256.New()
	var out io.Writer = h
	if tw != nil {
		mode := int64(0644)
		if file.Executable {
			mode = 0755
		}
		if err := tw.WriteHeader(&tar.Header{Name: file.Target, Typeflag: tar.TypeReg, Mode: mode, Size: size}); err != nil {
			return 0, err
		}
		out = io.MultiWriter(tw, h)
	}
	n, err := io.Copy(out, io.LimitReader(src, size+1))
	if err != nil {
		return 0, err
	}
	if n != size {
		return 0, errors.New("pack file changed size during transfer")
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != file.SHA256 {
		return 0, errors.New("SHA-256 mismatch")
	}
	return size, nil
}
