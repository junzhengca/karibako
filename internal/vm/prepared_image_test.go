//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageHelperAndSandboxesShareMemoryBudget(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "limits.toml"), []byte("memory_budget_mib = 768\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sp := Spec{Name: "sandbox", ID: newID(), MemoryMiB: 512}
	dir, _ := s.Dir(sp.Name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "instance.json"), sp); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(s.Home, "locks", imageMemoryPrefix+"stale")
	if err := os.WriteFile(stale, nil, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := s.reserveImageMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if lock, err := s.admit(sp, ""); err == nil {
		lock.Close()
		t.Fatal("admitted sandbox while image helper was using its budget")
	} else if !strings.Contains(err.Error(), "256 MiB short") {
		t.Fatalf("unexpected sandbox denial: %v", err)
	}
	ctx := context.Background()
	ticket, err := s.enqueueMemory(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.Close()
	ticketName := filepath.Base(ticket.Name())
	if ready, err := s.memoryTicketReady(ctx, sp, ticketName); err != nil || ready {
		t.Fatalf("queue eligible while helper has its reservation: ready=%t err=%v", ready, err)
	}
	release()
	for range 3 {
		if release, err := s.reserveImageMemory(ctx); err == nil {
			release()
			t.Fatal("image helper bypassed an already eligible sandbox")
		} else if !strings.Contains(err.Error(), "host memory admission is queued for sandbox sandbox") {
			t.Fatalf("unexpected helper priority error: %v", err)
		}
	}
	lock, err := s.admit(sp, ticketName)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if release, err := s.reserveImageMemory(context.Background()); err == nil {
		release()
		t.Fatal("admitted image helper while sandbox was using its budget")
	} else if !strings.Contains(err.Error(), "256 MiB short") {
		t.Fatalf("unexpected helper denial: %v", err)
	}
}

func TestPreparedImageMustMatchPublishedDigest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "image.qcow2")
	contents := []byte("prepared image")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPreparedImage(dir); err == nil {
		t.Fatal("accepted an image before its digest was published")
	}
	digest := fmt.Sprintf("%x\n", sha256.Sum256(contents))
	if err := os.WriteFile(filepath.Join(dir, "image.sha256"), []byte(digest), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := checkPreparedImage(dir); err != nil || got != path {
		t.Fatalf("verified image = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("changed image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPreparedImage(dir); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("corrupt image returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "changed image" {
		t.Fatalf("verification changed the image to %q, %v", got, err)
	}
}
