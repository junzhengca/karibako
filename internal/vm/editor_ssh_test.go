//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package vm

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorSSHProfilePinsOneInstance(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state 50% complete"))
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	old := Spec{Name: "editor", ID: newID()}
	var profile bytes.Buffer
	if err := store.WriteSSHConfig(old, &profile); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Host karibako-editor-" + old.ID, "User agent", "IdentitiesOnly yes",
		"HostKeyAlias karibako", "StrictHostKeyChecking yes", "GlobalKnownHostsFile none",
		"state 50%% complete", " _ssh-proxy "} {
		if !strings.Contains(profile.String(), line) {
			t.Errorf("missing %q in %s", line, &profile)
		}
	}

	dir, err := store.Dir(old.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "instance.json"), Spec{Name: old.Name, ID: newID()}); err != nil {
		t.Fatal(err)
	}
	err = store.ProxyEditorSSH(context.Background(), old.Name, old.ID, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no longer has instance ID") {
		t.Fatalf("old profile did not refuse replacement sandbox: %v", err)
	}
}
