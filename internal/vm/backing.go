//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
)

type qcowInfo struct {
	VirtualSize   int64  `json:"virtual-size"`
	Backing       string `json:"backing-filename"`
	BackingFormat string `json:"backing-filename-format"`
	Specific      struct {
		Data struct {
			DataFile string `json:"data-file"`
		} `json:"data"`
	} `json:"format-specific"`
}

func inspectQCOW(img, path string, options ...string) (qcowInfo, error) {
	return inspectQCOWContext(context.Background(), img, path, options...)
}

func inspectQCOWContext(ctx context.Context, img, path string, options ...string) (qcowInfo, error) {
	var info qcowInfo
	// info without --backing-chain opens only this image, read-only.
	args := append([]string{"info", "-f", "qcow2", "--output=json"}, options...)
	out, err := exec.CommandContext(ctx, img, append(args, path)...).Output()
	if err != nil {
		return info, fmt.Errorf("inspect %s: %w", path, err)
	}
	err = json.Unmarshal(out, &info)
	return info, err
}

func standaloneBase(img, path string) error {
	_, err := inspectStandaloneBase(img, path)
	return err
}

func inspectStandaloneBase(img, path string) (qcowInfo, error) {
	info, err := inspectQCOW(img, path)
	if err != nil {
		return info, err
	}
	if info.Backing != "" || info.Specific.Data.DataFile != "" {
		return info, fmt.Errorf("base image %s must be a standalone qcow2 without a backing image or external data file", path)
	}
	return info, nil
}

// A supervisor exit contains text from a separate process. Confirm a missing
// backing file using the overlay metadata without interpreting QEMU's stderr.
func missingOverlayBacking(ctx context.Context, dir string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	img, err := tool("qemu-img")
	if err != nil {
		return false
	}
	info, err := inspectQCOWContext(ctx, img, filepath.Join(dir, "disk.qcow2"), "-U")
	if err != nil || info.Backing == "" {
		return false
	}
	base := info.Backing
	if !filepath.IsAbs(base) {
		base = filepath.Join(dir, base)
	}
	_, err = os.Stat(base)
	return errors.Is(err, os.ErrNotExist)
}

const windowsBaseDigestFile = "windows-base.sha256"

func writeBaseDigest(dir, digest string) error {
	return writeAtomic(filepath.Join(dir, windowsBaseDigestFile), []byte(strings.ToLower(digest)+"\n"))
}

// openWindowsBacking runs with running.lock held. A legacy instance has no evidence
// of the creation-time digest, even if its original checkout is still present.
func (s Store) openWindowsBacking(sp Spec, originalSHA256 string) (*os.File, error) {
	dir, _ := s.Dir(sp.Name)
	b, err := os.ReadFile(filepath.Join(dir, windowsBaseDigestFile))
	legacy := errors.Is(err, os.ErrNotExist)
	if err != nil && !legacy {
		return nil, err
	}
	digest := strings.TrimSpace(string(b))
	if legacy {
		if originalSHA256 == "" {
			return nil, fmt.Errorf("sandbox %s has no recorded Windows base digest; use the original trusted SHA-256: karibako start %s --image-sha256 ORIGINAL_SHA256", sp.Name, sp.Name)
		}
		digest = originalSHA256
	} else if originalSHA256 != "" && !strings.EqualFold(originalSHA256, digest) {
		return nil, fmt.Errorf("sandbox %s already pins a different Windows base SHA-256 (%s)", sp.Name, digest)
	}
	img, err := tool("qemu-img")
	if err != nil {
		return nil, err
	}
	info, err := inspectQCOW(img, filepath.Join(dir, "disk.qcow2"))
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(info.Backing) || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" {
		return nil, fmt.Errorf("unsupported Windows overlay backing or external data file for %s", sp.Name)
	}
	filename, err := filepath.Rel(filepath.Join(s.Home, "images"), info.Backing)
	if err != nil {
		return nil, err
	}
	pin, err := assets.OpenLocalImage(s.Home, filename, digest)
	if err != nil {
		return nil, fmt.Errorf("restore the original Windows base for %s: %w", sp.Name, err)
	}
	if err = standaloneBase(img, pin.Name()); err == nil && legacy {
		err = writeBaseDigest(dir, digest)
	}
	if err != nil {
		pin.Close()
		return nil, err
	}
	return pin, nil
}

// PinLegacyWindowsBase records the owner-supplied original digest only for a stopped
// Windows guest and only after verifying the actual base referenced by its overlay.
func (s Store) PinLegacyWindowsBase(sp Spec, digest string) error {
	if !sp.IsWindowsGuest() {
		return errors.New("--image-sha256 on start is only for Windows guests")
	}
	dir, _ := s.Dir(sp.Name)
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	pin, err := s.openWindowsBacking(sp, digest)
	if err != nil {
		return err
	}
	return pin.Close()
}
