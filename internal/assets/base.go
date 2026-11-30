// Package assets maintains the verified, shared Alpine base image.
package assets

import (
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	BaseFilename = "nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2"
	BaseURL      = "https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/cloud/" + BaseFilename
	BaseSHA512   = "d893833178d583b557a98d8097df235290172447f13a18b5060b67705bd77b2e23105c9689a505948589aea9f3a70cb18461b9df03a00103b91567a4ed869c28"
)

// EnsureBase returns the base disk only after verifying its pinned SHA-512.
func EnsureBase(home string, offline bool) (string, error) {
	return ensureBase(home, offline, BaseURL, BaseSHA512, 128<<20)
}

func ensureBase(home string, offline bool, url, sum string, limit int64) (string, error) {
	if home == "" {
		return "", errors.New("empty Karibako home")
	}
	dir := filepath.Join(home, "images")
	path := filepath.Join(dir, BaseFilename)
	if offline {
		if err := verifyFile(path, sum, limit); err != nil {
			return "", fmt.Errorf("offline base image %s: %w", path, err)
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
	client := http.Client{Timeout: timeout}
	res, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("download base image: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download base image from %s: %s", url, res.Status)
	}
	tmp, err := os.CreateTemp(dir, ".base-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	err = verifyStream(res.Body, tmp, sum, limit)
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
	h := sha512.New()
	n, err := io.Copy(io.MultiWriter(h, dest), io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("%w: exceeds %d bytes", errInvalidImage, limit)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != sum {
		return fmt.Errorf("%w: SHA-512 mismatch (expected %s)", errInvalidImage, sum)
	}
	return nil
}
