//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
)

func TestPrintJSONAddsSchemaVersion(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{map[string]int{"a": 1}, `{"schema_version":1,"a":1}`},
		{struct{}{}, `{"schema_version":1}`},
		{[]int{1}, `{"schema_version":1,"items":[1]}`},
		{[]int(nil), `{"schema_version":1,"items":null}`},
	} {
		var out, compact bytes.Buffer
		if err := printJSON(&out, tc.value); err != nil {
			t.Fatal(err)
		}
		if err := json.Compact(&compact, out.Bytes()); err != nil || compact.String() != tc.want {
			t.Errorf("printJSON(%v) = %s, want %s", tc.value, out.Bytes(), tc.want)
		}
	}
	if rest, found := cutJSONFlag([]string{"a", "--json", "--", "--json"}); !found || !slices.Equal(rest, []string{"a", "--", "--json"}) {
		t.Errorf("cutJSONFlag = %v, %t", rest, found)
	}
}

func TestErrorCodesAreDocumented(t *testing.T) {
	var documented []clierr.Code
	for _, e := range errorCodeMeanings {
		documented = append(documented, e.code)
	}
	if !slices.Equal(documented, clierr.All) {
		t.Errorf("the CLI reference documents %v, clierr defines %v", documented, clierr.All)
	}
}

// TestReportingCommandsPrintOneJSONDocument classifies every command in the help. A reporting
// command (marked json in referenceNotes) maps to sample arguments: with --json it must end
// exactly as without it, print at most one versioned JSON document, and fail only with a
// documented error code. Other commands map to nil.
func TestReportingCommandsPrintOneJSONDocument(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	gen := strings.Repeat("a", 64)
	contract := map[string][][]string{
		"completion":           nil,
		"version":              {{"version"}},
		"doctor":               {{"doctor"}},
		"support-bundle":       nil,
		"check offline":        {{"check", "offline"}},
		"check windows-image":  {{"check", "windows-image", "--image", "missing.qcow2", "--image-sha256", gen}},
		"upgrade-check":        {{"upgrade-check"}},
		"install versions":     {{"install", "versions"}},
		"image pull":           nil,
		"image prepare":        nil,
		"image refs":           {{"image", "refs", gen}},
		"image reclaim":        {{"image", "reclaim", "preview"}, {"image", "reclaim", "apply", "missing.json"}},
		"init":                 nil,
		"config validate":      {{"config", "validate", "missing.toml"}},
		"pack init":            nil,
		"pack receipt":         {{"pack", "receipt", "box"}},
		"pack install":         nil,
		"pack list":            {{"pack", "list"}},
		"kit create":           nil,
		"kit import":           nil,
		"plan":                 {{"plan"}},
		"create":               {{"create", "new", "--config", "missing.toml"}},
		"run":                  nil,
		"replay":               nil,
		"reproduce":            {{"reproduce", "missing.json", "--repo", "missing", "--lock", "missing.json", "--artifact", "out"}},
		"recreate":             {{"recreate", "new", id}},
		"exec":                 nil,
		"task":                 {{"task", "box", "--result", "run"}, {"task", "missing", "--cancel", "run"}, {"task", "box", "--list"}},
		"matrix":               {{"matrix", "--repo", "missing", "--ref", "HEAD", "--task", "test"}},
		"matrix retry":         {{"matrix", "retry", "missing.json"}},
		"forward":              {{"forward", "box", "--list"}, {"forward", "box", "--project", "web"}, {"forward", "missing", "--background", "web", "8080", "80"}},
		"service grant":        {{"service", "grant", "missing", "--repo", "missing"}},
		"service revoke":       {{"service", "revoke", id, "binding"}},
		"service usage":        {{"service", "usage"}},
		"shell":                nil,
		"ssh-config":           nil,
		"mcp":                  nil,
		"export":               {{"export", "missing"}},
		"verify-export":        {{"verify-export", "box", gen}},
		"provenance record":    {{"provenance", "record", "test", "missing.json", gen, "out"}},
		"provenance find":      {{"provenance", "find", "missing"}},
		"fetch-artifact":       nil,
		"export-files":         {{"export-files", "box", gen}},
		"junit":                {{"junit", "box", gen, "junit.xml"}},
		"compare-junit":        {{"compare-junit", "test", "box", gen, "junit.xml"}},
		"compare-artifacts":    {{"compare-artifacts", "box", gen, "box", gen}},
		"compare-timings":      {{"compare-timings", "--before", "missing.json", "--after", "missing.json"}},
		"review":               nil,
		"review-worktree":      nil,
		"exports":              {{"exports", "box"}},
		"compare-exports":      nil,
		"inspect-checkpoint":   {{"inspect-checkpoint", "missing"}},
		"compare-checkpoints":  {{"compare-checkpoints", "missing", "other"}},
		"review-packet create": {{"review-packet", "create", "box", gen, "packet.tar"}},
		"review-packet verify": {{"review-packet", "verify", "missing.tar"}},
		"stop":                 nil,
		"start":                nil,
		"destroy":              {{"destroy", "box", "--check"}},
		"checkpoint":           nil,
		"restore":              {{"restore", "missing", "new"}},
		"compact":              {{"compact", "missing"}},
		"grow":                 {{"grow", "missing", "20"}},
		"resume-setup":         nil,
		"idle":                 {{"idle", "box"}},
		"list":                 {{"list"}},
		"inspect":              {{"inspect", "box"}},
		"logs":                 nil,
		"wait":                 {{"wait", "box", "--id", id, "--state", "stopped", "--timeout", "1s"}},
		"disk-usage":           {{"disk-usage"}},
		"browse":               nil,
		"dashboard":            nil,
		"cleanup preview":      {{"cleanup", "preview", "--older-than", "1h"}},
		"cleanup apply":        {{"cleanup", "apply", "missing.json"}},
		"archive":              nil,
		"verify-archive":       {{"verify-archive", "missing.tar"}},
		"import-archive":       {{"import-archive", "missing.tar", "new"}},
	}
	var samples [][]string
	for _, c := range commands {
		args, classified := contract[c.Name]
		if !classified {
			t.Errorf("classify the new command %q in this test and in referenceNotes", c.Name)
		}
		if (args != nil) != referenceNotes[c.Name].json {
			t.Errorf("command %q: test sample and referenceNotes json mark disagree", c.Name)
		}
		samples = append(samples, args...)
	}
	documented := map[clierr.Code]bool{}
	for _, code := range clierr.All {
		documented[code] = true
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(root, "no-qemu"))
	store, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := store.Dir("box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(`{"name":"box","id":"`+id+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		status int
		code   clierr.Code
		error  string
	}
	run := func(args []string) (outcome, []byte) {
		var stdout, stderr bytes.Buffer
		result := outcome{status: runCLI(t.Context(), append([]string{"--error-format=json"}, args...), nil, &stdout, &stderr)}
		if result.status != 0 {
			lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
			var record struct {
				Code    clierr.Code `json:"code"`
				Message string      `json:"message"`
			}
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &record); err != nil {
				t.Errorf("%v: no error record in %q", args, stderr.String())
			}
			result.code, result.error = record.Code, record.Message
		}
		return result, stdout.Bytes()
	}
	for _, args := range samples {
		plain, _ := run(args)
		result, stdout := run(append(slices.Clone(args), "--json"))
		// A command that ignored or rejected --json would end differently.
		if result != plain {
			t.Errorf("%v --json: got %+v, without --json %+v", args, result, plain)
		}
		if result.status != 0 && !documented[result.code] {
			t.Errorf("%v --json: undocumented error code %q", args, result.code)
		}
		if result.status != 0 && len(stdout) == 0 {
			continue
		}
		var document struct {
			SchemaVersion *int `json:"schema_version"`
		}
		decoder := json.NewDecoder(bytes.NewReader(stdout))
		if err := decoder.Decode(&document); err != nil || document.SchemaVersion == nil || *document.SchemaVersion != jsonSchemaVersion {
			t.Errorf("%v --json: stdout is not a versioned JSON object: %v", args, err)
		} else if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			t.Errorf("%v --json: stdout has more than one JSON document", args)
		}
	}
}
