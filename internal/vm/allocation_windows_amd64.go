package vm

import (
	"encoding/binary"
	"os"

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
	var data [24]byte
	if err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), class, &data[0], uint32(len(data))); err != nil {
		return 0, &os.PathError{Op: "read allocation", Path: path, Err: err}
	}
	// The first 64 bits are CompressedFileSize for files or AllocationSize for directories.
	return int64(binary.LittleEndian.Uint64(data[:8])), nil
}
