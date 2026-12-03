//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func uefiFirmwarePaths() (code, vars string, err error) {
	q, err := tool(qemuSystemBinary)
	if err != nil {
		return "", "", err
	}
	qDir := filepath.Dir(q)
	dirs := []string{
		filepath.Join(qDir, "share"),
		filepath.Join(qDir, "..", "share", "qemu"),
	}
	if resolved, err := filepath.EvalSymlinks(q); err == nil {
		rDir := filepath.Dir(resolved)
		dirs = append(dirs, filepath.Join(rDir, "share"), filepath.Join(rDir, "..", "share", "qemu"))
	}
	if runtime.GOOS == "linux" {
		dirs = append(dirs, "/usr/share/qemu", "/usr/share/edk2/ovmf", "/usr/share/OVMF")
	}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/share/qemu", "/usr/local/share/qemu")
	}
	for _, dir := range dirs {
		c := filepath.Join(dir, uefiCodeFilename)
		v := filepath.Join(dir, uefiVarsFilename)
		if isRegularFile(c) && isRegularFile(v) {
			return c, v, nil
		}
	}
	if runtime.GOOS == "linux" && GuestArch == "amd64" {
		const code = "/usr/share/OVMF/OVMF_CODE_4M.fd"
		const vars = "/usr/share/OVMF/OVMF_VARS_4M.fd"
		if isRegularFile(code) && isRegularFile(vars) {
			return code, vars, nil
		}
	}
	if runtime.GOOS == "linux" && GuestArch == "arm64" {
		const code = "/usr/share/AAVMF/AAVMF_CODE.fd"
		const vars = "/usr/share/AAVMF/AAVMF_VARS.fd"
		if isRegularFile(code) && isRegularFile(vars) {
			return code, vars, nil
		}
	}
	return "", "", fmt.Errorf("UEFI firmware (%s and %s) not found beside %s", uefiCodeFilename, uefiVarsFilename, q)
}

// sandboxUEFICode keeps a restored guest on its saved firmware across host updates.
func sandboxUEFICode(dir string) (string, error) {
	path := filepath.Join(dir, "uefi-code.fd")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		code, _, err := uefiFirmwarePaths()
		return code, err
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", fmt.Errorf("invalid saved UEFI firmware %s", path)
	}
	return path, nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func escapeQEMUValue(v string) string {
	return strings.ReplaceAll(v, ",", ",,")
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}
