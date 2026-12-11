package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateManifestRejectsNegativeLimits(t *testing.T) {
	diags := ValidateManifest([]byte("[limits]\nentries = -1\n"))
	if len(diags) != 1 || diags[0].Key != "limits" || !strings.Contains(diags[0].Message, "positive") {
		t.Fatalf("diagnostics: %v", diags)
	}
	if diags := ValidateManifest([]byte("[limits]\ntransfer_mib = 1024\n")); len(diags) != 0 {
		t.Fatalf("valid limits: %v", diags)
	}
}

func TestArtifactQuotaIsCappedByHost(t *testing.T) {
	home := t.TempDir()
	for _, c := range []struct {
		host    string
		project int
		want    int64
	}{
		{"", 0, 256 << 20},
		{"", 64, 64 << 20},
		{"max_artifacts_mib = 32\n", 0, 32 << 20},
		{"max_artifacts_mib = 32\n", 64, 32 << 20},
		{"max_artifacts_mib = 32\n", 16, 16 << 20},
	} {
		if err := os.WriteFile(filepath.Join(home, "limits.toml"), []byte(c.host), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := ArtifactQuota(home, c.project)
		if err != nil || got != c.want {
			t.Fatalf("ArtifactQuota(%q, %d) = %d, %v; want %d", c.host, c.project, got, err, c.want)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "limits.toml"), []byte("max_artifacts_mib = 1024\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ArtifactQuota(home, 0); err == nil {
		t.Fatal("accepted a host maximum above the transfer limit")
	}
}
