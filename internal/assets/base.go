// Package assets maintains verified, shared guest base images.
package assets

import (
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// EnsureBase returns the base disk only after verifying its pinned SHA-512.
func EnsureBase(home string, offline bool) (string, error) {
	return ensureBase(home, offline, BaseURL, BaseSHA512, baseLimit)
}

func ensureBase(home string, offline bool, url, sum string, limit int64) (string, error) {
	return cache(home, BaseFilename, url, sum, limit, offline, "")
}

func cache(home, filename, url, sum string, limit int64, offline bool, local string) (string, error) {
	if home == "" {
		return "", errors.New("empty Karibako home")
	}
	dir := filepath.Join(home, "images")
	path := filepath.Join(dir, filename)
	if offline && local == "" {
		if err := verifyFile(path, sum, limit); err != nil {
			return "", fmt.Errorf("offline input %s (expected digest %s): %w", path, sum, err)
		}
		return path, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// The OS releases the lock on exit, including after a crash.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	const timeout = 10 * time.Minute
	deadline := time.Now().Add(timeout + time.Minute)
	for {
		ok, err := tryLock(lock)
		if err != nil {
			return "", err
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out waiting for download lock on %s", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := verifyFile(path, sum, limit); err == nil {
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errInvalidImage) {
		return "", err
	}
	var source io.ReadCloser
	if local != "" {
		file, err := openImageFile(home, local)
		if err != nil {
			return "", err
		}
		defer file.Close()
		source = file
	} else {
		client := http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, previous []*http.Request) error {
			if len(previous) >= 10 {
				return errors.New("too many image download redirects")
			}
			if previous[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("image download redirects must use HTTPS")
			}
			return nil
		}}
		res, err := client.Get(url)
		if err != nil {
			return "", fmt.Errorf("download base image: %w", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return "", fmt.Errorf("download base image from %s: %s", url, res.Status)
		}
		source = res.Body
	}
	tmp, err := os.CreateTemp(dir, ".base-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	err = verifyStream(source, tmp, sum, limit)
	closeErr := tmp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

var errInvalidImage = errors.New("invalid base image")

func verifyFile(path, sum string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file at %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return verifyStream(f, io.Discard, sum, limit)
}

func verifyStream(r io.Reader, dest io.Writer, sum string, limit int64) error {
	var h hash.Hash = sha512.New()
	algorithm := "SHA-512"
	if len(sum) == sha256.Size*2 {
		h = sha256.New()
		algorithm = "SHA-256"
	}
	n, err := io.Copy(io.MultiWriter(h, dest), io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("%w: exceeds %d bytes", errInvalidImage, limit)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != sum {
		return fmt.Errorf("%w: %s mismatch (expected %s)", errInvalidImage, algorithm, sum)
	}
	return nil
}

// OpenLocalImage verifies a user-supplied base image inside KARIBAKO_HOME/images
// against its pinned SHA-256. On Windows the returned handle excludes writers and replacement.
func OpenLocalImage(home, filename, sum string) (*os.File, error) {
	sum = strings.ToLower(sum)
	if !sha256Hex.MatchString(sum) {
		return nil, errors.New("invalid base image SHA-256 digest")
	}
	f, err := openImageFile(home, filename)
	if err != nil {
		return nil, err
	}
	full := f.Name()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		f.Close()
		return nil, err
	}
	got := fmt.Sprintf("%x", h.Sum(nil))
	if got != sum {
		f.Close()
		return nil, fmt.Errorf("%w: SHA-256 mismatch for %s (got %s, expected %s)", errInvalidImage, full, got, sum)
	}
	return f, nil
}

func openImageFile(home, filename string) (*os.File, error) {
	if home == "" {
		return nil, errors.New("empty Karibako home")
	}
	if !filepath.IsLocal(filename) || strings.ContainsAny(filename, `/\`) || !strings.HasSuffix(strings.ToLower(filename), ".qcow2") {
		return nil, fmt.Errorf("invalid base image filename %q", filename)
	}
	dir := filepath.Join(home, "images")
	full := filepath.Join(dir, filename)
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("base image %s not found; place the prepared .qcow2 image in %s", full, dir)
		}
		return nil, err
	}
	if dirInfo.Mode().Type() != os.ModeDir {
		return nil, fmt.Errorf("unsafe image directory %s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(filename)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("base image %s not found; place the prepared .qcow2 image in %s", full, dir)
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file at %s", full)
	}
	f, err := openLocalImage(root, filename)
	if err != nil {
		return nil, err
	}

	// Check the file actually opened, including the Windows no-follow handle.
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, fmt.Errorf("base image changed while opening %s", full)
	}
	return f, nil
}
