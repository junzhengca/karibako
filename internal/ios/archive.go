package ios

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const transferLimit = 256 << 20
const entryLimit = 10000

func extractWorkspace(dir string, body io.Reader) error {
	zip, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	defer zip.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	source := tar.NewReader(zip)
	var size int64
	for entries := 0; ; entries++ {
		header, err := source.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if entries >= entryLimit || header.Size > transferLimit-size {
			return errors.New("iOS workspace exceeds the transfer limit")
		}
		size += header.Size
		name := strings.TrimPrefix(strings.TrimSuffix(header.Name, "/"), "./")
		if header.Typeflag == tar.TypeXGlobalHeader || (name == "." && header.Typeflag == tar.TypeDir) {
			continue
		}
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
			return fmt.Errorf("invalid iOS workspace path %q", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0700)
		case tar.TypeReg:
			if err = root.MkdirAll(path.Dir(name), 0700); err != nil {
				return err
			}
			f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|fs.FileMode(header.Mode)&0100)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, source)
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported iOS workspace archive member %q", name)
		}
		if err != nil {
			return err
		}
	}
}

func archiveArtifacts(dir string, output io.Writer) error {
	zip := gzip.NewWriter(output)
	archive := tar.NewWriter(zip)
	var size int64
	var entries int
	err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return err
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		entries++
		if entries > entryLimit || info.Size() > transferLimit-size {
			return errors.New("iOS artifacts exceed the transfer limit")
		}
		size += info.Size()
		name, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		header := &tar.Header{Name: filepath.ToSlash(name), Mode: 0600, Size: info.Size()}
		if err = archive.WriteHeader(header); err != nil {
			return err
		}
		in, err := os.Open(file)
		if err != nil {
			return err
		}
		_, err = io.CopyN(archive, in, info.Size())
		return errors.Join(err, in.Close())
	})
	return errors.Join(err, archive.Close(), zip.Close())
}
