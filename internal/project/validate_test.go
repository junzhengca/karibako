package project

import (
	"strings"
	"testing"
)

func TestValidateManifestReportsEveryProblem(t *testing.T) {
	const manifest = `extra = 1

[guest]
distro = "alpine"
colour = "blue"

[resources]
vcpus = "two"

[hooks]
setup = [[""]]

[tasks]
build = ["go", "build"]
lint = { argv = ["vet"], needs = ["missing"] }
a = { argv = ["true"], needs = ["b"] }
b = { argv = ["true"], needs = ["a"] }
bad = { argv = ["true"], timeout = 5 }

[profiles.quick.resources]
memory_mib = 64

[profiles.quick.tasks]
build = { argv = ["go"], needs = ["nope"] }
`
	got := ValidateManifest([]byte(manifest))
	want := []Diagnostic{
		{Key: "extra", Line: 1, Column: 1, Message: "unknown key"},
		{Key: "guest.colour", Line: 5, Column: 1, Message: "unknown key"},
		{Key: "resources.vcpus", Line: 8, Column: 9, Message: "cannot decode TOML string into struct field project.manifestResources.CPUs of type *int"},
		{Key: "hooks.setup", Line: 11, Column: 1, Message: "invalid argv for guest setup hook 1"},
		{Key: "tasks.lint.needs", Line: 15, Column: 26, Message: `task "lint" depends on unknown task "missing"`},
		{Key: "tasks.a.needs", Line: 16, Column: 24, Message: "task dependency cycle: a -> b -> a"},
		{Key: "tasks.bad", Line: 18, Column: 1, Message: `guest task "bad" timeout must be a positive duration string`},
		{Key: "profiles.quick.resources", Line: 20, Column: 17, Message: `profile "quick": resources require 1–32 vcpus, 512–65536 memory_mib, and 2–128 disk_gib`},
		{Key: "profiles.quick.tasks.build.needs", Line: 24, Column: 26, Message: `profile "quick": task "build" depends on unknown task "nope"`},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d diagnostics, want %d:\n%v", len(got), len(want), got)
	}
	for i, d := range got {
		w := want[i]
		if d.Key != w.Key || d.Line != w.Line || d.Message != w.Message || d.Column != w.Column {
			t.Errorf("diagnostic %d = %+v, want %+v", i, d, w)
		}
	}
}

func TestValidateManifestAcceptsHostSpecificSettings(t *testing.T) {
	for _, manifest := range []string{
		"[tasks]\nbuild = [\"go\", \"build\"]\n",
		"[guest]\nos = \"windows\"\nimage_alias = \"win11\"\n",
		"[guest]\nos = \"windows\"\nimage = \"win.qcow2\"\nsha256 = \"" + strings.Repeat("a", 64) + "\"\n",
		"[[services]]\nname = \"api\"\nkind = \"http\"\nport = 8080\nmethods = [\"GET\"]\n",
	} {
		if got := ValidateManifest([]byte(manifest)); len(got) != 0 {
			t.Errorf("%q: %v", manifest, got)
		}
	}
}

func TestValidateManifestLocatesSettingsErrors(t *testing.T) {
	got := ValidateManifest([]byte("[guest]\ndistro = \"debian\"\n\n[resources]\nmemory_mib = 128\n"))
	if len(got) != 1 || got[0].Key != "resources" || got[0].Line != 4 {
		t.Fatalf("got %+v", got)
	}
}

func TestValidateManifestStopsAtSyntaxErrors(t *testing.T) {
	got := ValidateManifest([]byte("[tasks]\nbuild = [\"go\"\n"))
	if len(got) != 1 || got[0].Line != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestValidateManifestRejectsArtifactQuotaAboveTransferLimit(t *testing.T) {
	got := ValidateManifest([]byte("[limits]\nartifacts_mib = 1024\n"))
	if len(got) != 1 || got[0].Key != "limits" || !strings.Contains(got[0].Message, "artifacts_mib") {
		t.Fatalf("diagnostics = %+v", got)
	}
}
