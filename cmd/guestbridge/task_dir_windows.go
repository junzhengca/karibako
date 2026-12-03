package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// CreateProcess accepts a directory path, so hold its canonical components
// without FILE_SHARE_DELETE to prevent replacement between lookup and chdir.
func taskDirectoryPath(workspace string, directory *os.File, info os.FileInfo) (workingDirectory, error) {
	var result workingDirectory
	path, base, err := resolveTaskDirectory(workspace, directory, info)
	if err != nil {
		return result, err
	}
	relative, err := filepath.Rel(base, path)
	if err != nil {
		return result, err
	}
	var locks []*os.File
	release := func() {
		for _, f := range locks {
			f.Close()
		}
	}
	current := base
	for _, component := range append([]string{"."}, strings.Split(relative, string(filepath.Separator))...) {
		current = filepath.Join(current, component)
		f, err := lockTaskDirectory(current)
		if err != nil {
			release()
			return result, err
		}
		locks = append(locks, f)
	}
	final, err := locks[len(locks)-1].Stat()
	if err != nil || !os.SameFile(info, final) {
		release()
		return result, errors.New("working directory changed while resolving the task")
	}
	return workingDirectory{path: path, release: release}, nil
}

func lockTaskDirectory(path string) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		windows.CloseHandle(handle)
		return nil, errors.New("working directory changed while resolving the task")
	}
	return os.NewFile(uintptr(handle), path), nil
}
