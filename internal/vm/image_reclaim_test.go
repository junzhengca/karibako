//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/project"
)

func TestImageReclaimHonorsConcurrentImageAcquisition(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := s.LockImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Millisecond)
	defer cancel()
	_, err = s.ApplyImageReclaim(ctx, ImageReclaimSelection{Version: 1, Digests: []string{strings.Repeat("a", 64)}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("reclaim bypassed image acquisition lock: %v", err)
	}
}

func TestWindowsImageCheckHonorsConcurrentReclaim(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := s.LockImages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Millisecond)
	defer cancel()
	_, err = s.PrepareWindowsCheck(ctx, "windows-image-check", "", project.DefaultConfig(project.GuestWindows))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Windows image check bypassed image reclaim lock: %v", err)
	}
}
