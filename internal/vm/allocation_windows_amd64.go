package vm

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func allocatedBytes(path string, info os.FileInfo) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|windows.O_FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	class := uint32(windows.FileCompressionInfo)
	if info.IsDir() {
		class = windows.FileStandardInfo
	}
	// Both native records start with an aligned LARGE_INTEGER followed by
	// fields we do not need. Reserve enough space for the larger record.
	var data struct {
		Bytes int64
		Rest  [16]byte
	}
	if err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), class, (*byte)(unsafe.Pointer(&data)), uint32(unsafe.Sizeof(data))); err != nil {
		return 0, &os.PathError{Op: "read allocation", Path: path, Err: err}
	}
	// The first 64 bits are CompressedFileSize for files or AllocationSize for directories.
	return data.Bytes, nil
}
