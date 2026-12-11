package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSecretRules(t *testing.T) {
	for _, tc := range []struct{ name, content, rule string }{
		{".env", "", "dotenv file"},
		{"app/.env.local", "", "dotenv file"},
		{"certs/server.PEM", "", "PEM file"},
		{".aws/credentials", "", "AWS credentials file"},
		{"home/.aws/credentials", "", "AWS credentials file"},
		{"keys/id_ed25519", "", "SSH private key file"},
		{"deploy.key", "x\n-----BEGIN OPENSSH PRIVATE KEY-----\n", "private key header"},
		{"notes.txt", "-----BEGIN PRIVATE KEY-----", "private key header"},
		{".npmrc", "//registry.npmjs.org/:_authToken=abc\n", "npm token"},
		{".npmrc", "registry=https://registry.npmjs.org/\n", ""},
		{"keys/id_ed25519.pub", "ssh-ed25519 AAAA", ""},
		{"aws/credentials.go", "", ""},
		{"README.md", "-----BEGIN PUBLIC KEY-----", ""},
	} {
		if got := secretRule(tc.name, []byte(tc.content)); got != tc.rule {
			t.Errorf("secretRule(%q) = %q, want %q", tc.name, got, tc.rule)
		}
	}
}

func TestSnapshotSecretScanIsBounded(t *testing.T) {
	dir := t.TempDir()
	late := strings.Repeat("x", secretScanBytes) + "-----BEGIN RSA PRIVATE KEY-----"
	for name, content := range map[string]string{
		"early.txt": "-----BEGIN RSA PRIVATE KEY-----",
		"late.txt":  late,
		".env":      "TOKEN=1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, _, findings, err := SnapshotFiles(dir, ".env")
	if err != nil {
		t.Fatal(err)
	}
	want := []SecretFinding{{Path: "early.txt", Rule: "private key header"}}
	if !reflect.DeepEqual(findings, want) {
		t.Fatalf("findings = %+v, want %+v", findings, want)
	}
	if err := AllowSecrets(findings, nil); err == nil || !strings.Contains(err.Error(), "early.txt") || !strings.Contains(err.Error(), "--allow-secret") {
		t.Fatalf("unapproved finding error = %v", err)
	}
	if err := AllowSecrets(findings, []string{"early.txt"}); err != nil || !findings[0].Allowed {
		t.Fatalf("approved finding: %v %+v", err, findings)
	}
}

func TestApprovedFileSecretFindings(t *testing.T) {
	src := t.TempDir()
	git(t, src, "init", "-b", "main")
	write(t, src, ".env.test", "TOKEN=1")
	write(t, src, "fixture.json", "{}")
	approved, err := OpenApprovedFiles(src, []string{".env.test", "fixture.json"})
	if err != nil {
		t.Fatal(err)
	}
	defer approved.Close()
	findings, err := approved.SecretFindings()
	if err != nil {
		t.Fatal(err)
	}
	if want := []SecretFinding{{Path: ".env.test", Rule: "dotenv file"}}; !reflect.DeepEqual(findings, want) {
		t.Fatalf("findings = %+v, want %+v", findings, want)
	}
}
