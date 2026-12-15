package seed

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdomanski/iso9660"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSeedBindsClientAndServerKeys(t *testing.T) {
	assets := t.TempDir()
	bridge := filepath.Join(assets, "guestbridge")
	if err := os.WriteFile(bridge, []byte("linux binary"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(assets, "apks"), 0700); err != nil {
		t.Fatal(err)
	}
	apk := []byte("test package")
	if err := os.WriteFile(filepath.Join(assets, "apks", "git-test.apk"), apk, 0600); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf("%x  git-test.apk\n", sha256.Sum256(apk))
	var previous []byte
	for range 2 {
		dir := t.TempDir()
		if err := create(dir, bridge, manifest); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(filepath.Join(dir, "seed.iso"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := iso9660.OpenImage(f)
		if err != nil {
			t.Fatal(err)
		}
		label, err := img.Label()
		if err != nil || strings.TrimSpace(label) != "CIDATA" {
			t.Fatalf("label %q, %v", label, err)
		}
		root, err := img.RootDir()
		if err != nil {
			t.Fatal(err)
		}
		files, err := root.GetChildren()
		if err != nil {
			t.Fatal(err)
		}
		contents := map[string][]byte{}
		for _, file := range files {
			if !file.IsDir() {
				contents[file.Name()], err = io.ReadAll(file.Reader())
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if bytes.Contains(contents["user-data"], []byte{13}) {
			t.Fatal("guest shell script contains a carriage return")
		}
		if !bytes.Contains(contents["user-data"], []byte("APPEND .*\\)$/\\1 no_timer_check/' /boot/extlinux.conf")) {
			t.Fatal("x86 guests do not skip the kernel's IO-APIC timer check after the first boot")
		}
		if !bytes.HasPrefix(contents["user-data"], []byte("#!/bin/sh\n")) || len(contents["meta-data"]) == 0 || string(contents["guestbridge"]) != "linux binary" {
			t.Fatal("missing NoCloud bootstrap or bridge")
		}
		server, err := ssh.ParsePrivateKey(contents["hostkey"])
		if err != nil {
			t.Fatal(err)
		}
		verify, err := knownhosts.New(filepath.Join(dir, "known_hosts"))
		if err != nil {
			t.Fatal(err)
		}
		if err = verify("karibako:22", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 22}, server.PublicKey()); err != nil {
			t.Fatal(err)
		}
		identity, err := os.ReadFile(filepath.Join(dir, "identity"))
		if err != nil {
			t.Fatal(err)
		}
		client, err := ssh.ParsePrivateKey(identity)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(contents["authorized"], ssh.MarshalAuthorizedKey(client.PublicKey())) {
			t.Fatal("authorized key does not match host identity")
		}
		if bytes.Equal(identity, previous) {
			t.Fatal("private key shared across seeds")
		}
		previous = identity
		if err = create(dir, bridge, manifest); err == nil {
			t.Fatal("overwrote existing VM identity")
		}
	}
	if err := create(t.TempDir(), bridge, strings.Repeat("0", 64)+"  git-test.apk"); err == nil {
		t.Fatal("included corrupt APK")
	}
}

func TestWindowsSeedBindsKeysAndEmbedsBridge(t *testing.T) {
	assets := t.TempDir()
	bridge := filepath.Join(assets, "guestbridge.exe")
	if err := os.WriteFile(bridge, []byte("windows pe binary"), 0600); err != nil {
		t.Fatal(err)
	}
	var previous []byte
	for range 2 {
		dir := t.TempDir()
		if err := CreateWindows(dir, bridge, Services{Token: "tok", Ports: map[string]int{"cache": 9092}}); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(filepath.Join(dir, "seed.iso"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := iso9660.OpenImage(f)
		if err != nil {
			t.Fatal(err)
		}
		label, err := img.Label()
		if err != nil || strings.TrimSpace(label) != "CIDATA" {
			t.Fatalf("label %q, %v", label, err)
		}
		root, err := img.RootDir()
		if err != nil {
			t.Fatal(err)
		}
		files, err := root.GetChildren()
		if err != nil {
			t.Fatal(err)
		}
		contents := map[string][]byte{}
		for _, file := range files {
			if !file.IsDir() {
				contents[file.Name()], err = io.ReadAll(file.Reader())
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if !bytes.HasPrefix(contents["user-data"], []byte("#ps1_sysnative\r\n")) ||
			!bytes.Equal(contents["user-data"], contents["user-data.ps1"]) ||
			len(contents["meta-data"]) == 0 ||
			string(contents["guestbridge.exe"]) != "windows pe binary" {
			t.Fatalf("missing Windows bootstrap or bridge in seed: keys=%v", len(contents))
		}
		server, err := ssh.ParsePrivateKey(contents["hostkey"])
		if err != nil {
			t.Fatal(err)
		}
		verify, err := knownhosts.New(filepath.Join(dir, "known_hosts"))
		if err != nil {
			t.Fatal(err)
		}
		if err = verify("karibako:22", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 22}, server.PublicKey()); err != nil {
			t.Fatal(err)
		}
		identity, err := os.ReadFile(filepath.Join(dir, "identity"))
		if err != nil {
			t.Fatal(err)
		}
		client, err := ssh.ParsePrivateKey(identity)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(contents["authorized"], ssh.MarshalAuthorizedKey(client.PublicKey())) {
			t.Fatal("authorized key does not match host identity")
		}
		if bytes.Equal(identity, previous) {
			t.Fatal("private key shared across seeds")
		}
		previous = identity
		if err = CreateWindows(dir, bridge); err == nil {
			t.Fatal("overwrote existing Windows VM identity")
		}
	}
}
