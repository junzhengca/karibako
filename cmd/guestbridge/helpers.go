package main

import (
	"archive/tar"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
	"github.com/junzhengca/karibako/internal/task"
)

type guestPaths struct {
	workspace string
	artifacts string
	home      string
}

func isHelperCommand(name string) bool {
	switch name {
	case "exec", "exec-in", "exec-task", "exec-task-guard", task.ChainGuard, "init-empty", "import-git", "untar-workspace", "tar-artifacts", "install-packs":
		return true
	case "install-lfs", "lfs-clean", "lfs-smudge":
		return true
	default:
		return false
	case "checkout-sparse", "check-sparse-paths":
		return true
	}
}

func runHelper(args []string, paths guestPaths, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 {
		return 1, errors.New("missing helper command")
	}
	switch args[0] {
	case "exec":
		return helperExec(args[1:], paths.workspace, stdin, stdout, stderr)
	case "exec-in":
		return helperExecIn(args[1:], paths.workspace, stdin, stdout, stderr)
	case "exec-task":
		return helperExecTask(args[1:], paths.workspace, stdin, stdout, stderr)
	case "exec-task-guard":
		return helperTaskGuard(args[1:], stdin, stdout, stderr)
	case task.ChainGuard:
		return 1, errors.New("task dependencies require a Karibako host CLI that supports task chains")
	case "init-empty":
		if len(args) != 1 {
			return 1, errors.New("usage: guestbridge init-empty")
		}
		return 0, helperInitEmpty(paths.workspace, stderr)
	case "import-git":
		if len(args) == 3 && gitformat.ValidOID(args[1]) && args[2] == "--defer-checkout" {
			return 0, helperStageGit(paths.workspace, gitformat.FromOID(args[1]), stdin, stderr)
		}
		if len(args) != 2 || !gitformat.ValidOID(args[1]) {
			return 1, errors.New("usage: guestbridge import-git <commit-oid> [--defer-checkout]")
		}
		return 0, helperImportGit(paths.workspace, args[1], stdin, stderr)
	case "untar-workspace":
		if len(args) != 1 {
			return 1, errors.New("usage: guestbridge untar-workspace")
		}
		return 0, helperUntarWorkspace(paths.workspace, stdin, stderr)
	case "tar-artifacts":
		if len(args) != 1 {
			return 1, errors.New("usage: guestbridge tar-artifacts")
		}
		return 0, helperTarArtifacts(paths.artifacts, stdout)
	case "install-packs":
		if len(args) != 1 {
			return 1, errors.New("usage: guestbridge install-packs")
		}
		return 0, helperInstallPacks(paths.home, stdin)
	case "install-lfs":
		if len(args) != 2 || !gitformat.ValidOID(args[1]) {
			return 1, errors.New("usage: guestbridge install-lfs <commit-oid>")
		}
		return 0, helperInstallLFS(paths.workspace, args[1], stdin, stderr)
	case "lfs-clean", "lfs-smudge":
		if len(args) != 1 {
			return 1, fmt.Errorf("usage: guestbridge %s", args[0])
		}
		return 0, helperFilterLFS(paths.workspace, args[0] == "lfs-clean", stdin, stdout)
	case "checkout-sparse":
		if len(args) != 2 || !gitformat.ValidOID(args[1]) {
			return 1, errors.New("usage: guestbridge checkout-sparse <commit-oid>")
		}
		return 0, helperCheckoutSparse(paths.workspace, args[1], stdin, stderr)
	case "check-sparse-paths":
		if len(args) != 1 {
			return 1, errors.New("usage: guestbridge check-sparse-paths")
		}
		return 0, helperCheckSparsePaths(paths.workspace, stdin)
	default:
		return 1, fmt.Errorf("unknown helper command %q", args[0])
	}
}

func helperExec(args []string, workspace string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) != 1 {
		return 1, errors.New("usage: guestbridge exec <base64url-json-argv>")
	}
	raw, err := base64.RawURLEncoding.DecodeString(args[0])
	if err != nil {
		return 1, fmt.Errorf("decode argv: %w", err)
	}
	var argv []string
	if err := json.Unmarshal(raw, &argv); err != nil {
		return 1, fmt.Errorf("parse argv: %w", err)
	}
	return runGuestArgv(argv, workspace, "", task.Options{}, stdin, stdout, stderr)
}

func runGuestArgv(argv []string, workspace, pwd string, options task.Options, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 0 || argv[0] == "" {
		return 1, errors.New("missing guest command")
	}
	for _, a := range argv {
		if strings.ContainsRune(a, 0) {
			return 1, errors.New("NUL in guest argument")
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = workspace
	if pwd != "" || len(options.Env) != 0 {
		cmd.Env = cmd.Environ()
		if pwd != "" {
			cmd.Env = append(cmd.Env, "PWD="+pwd)
		}
		for _, name := range slices.Sorted(maps.Keys(options.Env)) {
			cmd.Env = append(cmd.Env, name+"="+options.Env[name])
		}
	}
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	duration, err := options.Duration()
	if err != nil {
		return 1, err
	}
	if duration == 0 {
		err = cmd.Run()
	} else {
		err = runTaskWithDeadline(cmd, duration)
	}
	if err != nil {
		var expired *task.TimeoutError
		if errors.As(err, &expired) {
			return task.TimeoutExitCode, err
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 127, err
	}
	return 0, nil
}

func runGit(dir string, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_LFS_SKIP_SMUDGE=1")
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

func prepareWorkspace(workspace string, format gitformat.Format, stderr io.Writer) error {
	entries, err := os.ReadDir(workspace)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("workspace already contains files")
	}
	if err := runGit(workspace, nil, io.Discard, stderr, "init", "-q", "-b", "work", "--template=", "--object-format="+string(format), "."); err != nil {
		return err
	}
	if err := runGit(workspace, nil, io.Discard, stderr, "config", "user.name", "Karibako Agent"); err != nil {
		return err
	}
	if err := runGit(workspace, nil, io.Discard, stderr, "config", "user.email", "agent@karibako.local"); err != nil {
		return err
	}
	return runGit(workspace, nil, io.Discard, stderr, "config", "core.autocrlf", "false")
}

func helperInitEmpty(workspace string, stderr io.Writer) error {
	if err := prepareWorkspace(workspace, gitformat.SHA1, stderr); err != nil {
		return err
	}
	return runGit(workspace, nil, io.Discard, stderr, "commit", "-q", "--allow-empty", "-m", "Initialize workspace")
}

func helperStageGit(workspace string, format gitformat.Format, stdin io.Reader, stderr io.Writer) error {
	if err := prepareWorkspace(workspace, format, stderr); err != nil {
		return err
	}
	return runGit(workspace, stdin, io.Discard, stderr, "index-pack", "--stdin", "--strict")
}

func helperImportGit(workspace, commit string, stdin io.Reader, stderr io.Writer) error {
	if err := helperStageGit(workspace, gitformat.FromOID(commit), stdin, stderr); err != nil {
		return err
	}
	return runGit(workspace, nil, io.Discard, stderr, "-c", "core.hooksPath="+os.DevNull, "reset", "-q", "--hard", commit)
}

func helperUntarWorkspace(workspace string, stdin io.Reader, stderr io.Writer) error {
	if err := prepareWorkspace(workspace, gitformat.SHA1, stderr); err != nil {
		return err
	}
	if err := extractSafeTar(stdin, workspace, true); err != nil {
		return err
	}
	if err := runGit(workspace, nil, io.Discard, stderr, "add", "-f", "--", "."); err != nil {
		return err
	}
	return runGit(workspace, nil, io.Discard, stderr, "commit", "-q", "--allow-empty", "-m", "Import workspace snapshot")
}

func helperTarArtifacts(artifacts string, stdout io.Writer) error {
	info, err := os.Lstat(artifacts)
	if err != nil {
		return err
	}
	if info.Mode().Type() != os.ModeDir {
		return errors.New("artifacts path must be an ordinary directory")
	}
	root, err := os.OpenRoot(artifacts)
	if err != nil {
		return err
	}
	defer root.Close()
	tw := tar.NewWriter(stdout)
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() && fi.Mode().Type() != fs.ModeDir {
			return errors.New("artifacts must be ordinary files or directories")
		}
		h := tar.Header{Name: name, Mode: 0644}
		if fi.IsDir() {
			h.Typeflag = tar.TypeDir
			h.Mode = 0755
			return tw.WriteHeader(&h)
		}
		h.Typeflag = tar.TypeReg
		h.Size = fi.Size()
		if fi.Mode()&0111 != 0 {
			h.Mode = 0755
		}
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.CopyN(tw, f, h.Size)
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func helperInstallPacks(home string, stdin io.Reader) error {
	if home == "" {
		return errors.New("missing guest home directory")
	}
	cur := home
	for _, part := range []string{".local", "share", "karibako"} {
		cur = filepath.Join(cur, part)
		if info, err := os.Lstat(cur); err == nil {
			if info.Mode().Type() != os.ModeDir {
				return fmt.Errorf("unsafe guest pack parent %s", cur)
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(cur, 0755); err != nil {
				return err
			}
		} else {
			return err
		}
	}
	final := filepath.Join(cur, "packs")
	if _, err := os.Lstat(final); err == nil {
		return errors.New("guest pack directory already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(cur, ".packs-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractSafeTar(stdin, stage, false); err != nil {
		return err
	}
	return os.Rename(stage, final)
}

func extractSafeTar(r io.Reader, dest string, forbidGit bool) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		isDir := h.Typeflag == tar.TypeDir
		if !isDir && h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return fmt.Errorf("unsupported tar entry type for %q", h.Name)
		}
		clean := strings.TrimPrefix(h.Name, "./")
		if isDir {
			clean = strings.TrimSuffix(clean, "/")
			if clean == "" || clean == "." {
				continue
			}
		}
		if !validRelTarPath(clean, forbidGit) {
			return fmt.Errorf("unsafe tar path %q", h.Name)
		}
		if h.Size < 0 {
			return fmt.Errorf("negative tar size for %q", h.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		if isDir {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		perm := os.FileMode(0644)
		if h.Mode&0111 != 0 {
			perm = 0755
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(f, tr, h.Size)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
}

func validRelTarPath(name string, forbidGit bool) bool {
	if name == "" || name == "." || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || strings.Contains(name, ":") {
		return false
	}
	if path.Clean(name) != name || !fs.ValidPath(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		if forbidGit && strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}
