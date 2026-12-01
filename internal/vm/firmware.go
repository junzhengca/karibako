//go:build (windows || linux) && amd64

package vm

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func uefiFirmwarePaths() (code, vars string, err error) {
	q, err := tool("qemu-system-x86_64")
	if err != nil {
		return "", "", err
	}
	dirs := []string{filepath.Join(filepath.Dir(q), "share")}
	if runtime.GOOS == "linux" {
		dirs = append(dirs, "/usr/share/qemu", "/usr/share/edk2/ovmf", "/usr/share/OVMF")
	}
	for _, dir := range dirs {
		c := filepath.Join(dir, "edk2-x86_64-code.fd")
		v := filepath.Join(dir, "edk2-i386-vars.fd")
		if isRegularFile(c) && isRegularFile(v) {
			return c, v, nil
		}
	}
	return "", "", fmt.Errorf("UEFI firmware (edk2-x86_64-code.fd and edk2-i386-vars.fd) not found beside %s", q)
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
