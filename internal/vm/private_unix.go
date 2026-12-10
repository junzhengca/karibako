//go:build (linux && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// privateModesMarker records that entries left by older releases were tightened once.
const privateModesMarker = ".private-modes"

// restrictHome makes every file this process and its children (Git, qemu-img, QEMU,
// supervisors) create owner-only, and once per home removes group and other access
// that older releases left behind. Chmod does not affect descriptors a live
// supervisor already holds, and the owner keeps full access.
func restrictHome(home string) {
	syscall.Umask(0077)
	marker := filepath.Join(home, privateModesMarker)
	if _, err := os.Lstat(marker); err == nil {
		return
	}
	walkShared(home, func(path string, mode fs.FileMode) { os.Chmod(path, mode&^0077) })
	// Entries the user cannot chmod stay visible to doctor.
	os.WriteFile(marker, nil, 0600)
}

// walkShared calls fn for each entry under home, other than symbolic links, that
// grants group or other access.
func walkShared(home string, fn func(string, fs.FileMode)) {
	filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().Perm()&0077 != 0 {
			fn(path, info.Mode().Perm())
		}
		return nil
	})
}

// CheckHomePermissions reports files and directories under home that other local users can access.
func (d *Diagnostics) CheckHomePermissions(home string) {
	var shared []string
	walkShared(home, func(path string, mode fs.FileMode) { shared = append(shared, fmt.Sprintf("%s (%04o)", path, mode)) })
	if len(shared) > 0 {
		d.add("home-permissions", fmt.Sprintf("%d entries under %s are accessible to other users, including %s", len(shared), home, shared[0]),
			"Run chmod -R go-rwx '"+strings.ReplaceAll(home, "'", `'\''`)+"'.")
	}
}
