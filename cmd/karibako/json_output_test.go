//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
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

// documentedErrorCodes reads the error table of the JSON contract.
func documentedErrorCodes(t *testing.T) map[clierr.Code]bool {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "json-output.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows checkouts use CRLF line endings.
	_, errorSection, _ := bytes.Cut(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("\n## Errors\n"))
	codes := map[clierr.Code]bool{}
	for _, match := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|").FindAllSubmatch(errorSection, -1) {
		codes[clierr.Code(match[1])] = true
	}
	return codes
}

func TestErrorCodesAreDocumented(t *testing.T) {
	documented := documentedErrorCodes(t)
	for _, code := range clierr.All {
		if !documented[code] {
			t.Errorf("error code %s is missing from docs/json-output.md", code)
		}
		delete(documented, code)
	}
	for code := range documented {
		t.Errorf("docs/json-output.md documents unknown error code %s", code)
	}
}

// TestReportingCommandsPrintOneJSONDocument classifies every usage line. A reporting command maps
// to sample arguments; it must accept --json and either print one versioned JSON document or fail
// with a documented error code that is not an argument error. Other commands map to nil.
func TestReportingCommandsPrintOneJSONDocument(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	gen := strings.Repeat("a", 64)
	contract := map[string][]string{
		"[--error-format json] COMMAND":                                                       nil,
		"completion bash|powershell":                                                          nil,
		"doctor [--json] [--boot-test] [--firmware bios|uefi]":                                {"doctor"},
		"support-bundle NAME OUTPUT.tar.gz [--check]":                                         nil,
		"check offline [--repo CHECKOUT] [--config FILE]":                                     {"check", "offline"},
		"check windows-image --image FILE --image-sha256 HEX [--firmware uefi|bios] [--json]": {"check", "windows-image", "--image", "missing.qcow2", "--image-sha256", gen},
		"upgrade-check [--active-version VERSION]":                                            {"upgrade-check"},
		"install versions": {"install", "versions"},
		"image pull [--repo CHECKOUT] [--config FILE] [--offline]": nil,
		"image prepare [--repo CHECKOUT] [--config FILE]":          nil,
		"image refs SHA256": {"image", "refs", gen},
		"image reclaim preview | image reclaim apply SELECTION.json":                     {"image", "reclaim", "preview"},
		"init [--dir DIRECTORY] [--guest linux|windows] --task TASK -- COMMAND [ARG...]": nil,
		"pack init [--dir DIRECTORY] FILE [FILE...]":                                     nil,
		"pack receipt NAME": {"pack", "receipt", "box"},
		"pack install --sha256 ARCHIVE_SHA256 NAME VERSION ARCHIVE": nil,
		"pack list":                       {"pack", "list"},
		"kit create FILE --repo CHECKOUT": nil,
		"kit import --sha256 DIGEST FILE": nil,
		"plan [--policy FILE] [--repo PATH] [--config PATH] [--ref REF] [--snapshot | --tracked-worktree | --index] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]":     {"plan"},
		"create NAME [--repo PATH] [--config PATH] [--ref HEAD] [--snapshot | --tracked-worktree | --index] [--offline] [--guest linux|windows] [--image FILE --image-sha256 HEX | --image-alias NAME]": {"create", "new", "--config", "missing.toml"},
		"run [--repo PATH] [--config PATH] [--tracked-worktree | --index] [--offline] -- COMMAND [ARG...]":                                                                                              nil,
		"replay ORIGINAL.json --repo CHECKOUT --lock FILE --receipt FILE [--offline]":                                                                                                                   nil,
		"reproduce ORIGINAL.json --repo CHECKOUT --lock FILE --artifact PATH [--artifact PATH ...]":                                                                                                     {"reproduce", "missing.json", "--repo", "missing", "--lock", "missing.json", "--artifact", "out"},
		"recreate NAME INSTANCE_ID [--offline]":                              {"recreate", "new", id},
		"exec NAME -- COMMAND [ARG...]":                                      nil,
		"task NAME [--wait-port PORT --wait-timeout DURATION] TASK [ARG...]": nil,
		"task NAME --receipt FILE TASK [ARG...]":                             nil,
		"task NAME --background TASK [ARG...]":                               nil,
		"task NAME --result RUN_ID":                                          {"task", "box", "--result", "run"},
		"task NAME --cancel RUN_ID":                                          {"task", "missing", "--cancel", "run"},
		"matrix --repo CHECKOUT --ref REF --task TASK [--ref REF] [--task TASK] [--workers N] [--fail-fast] [--cases FILE --shards N]": {"matrix", "--repo", "missing", "--ref", "HEAD", "--task", "test"},
		"matrix retry MATRIX.json":          {"matrix", "retry", "missing.json"},
		"forward NAME HOST_PORT GUEST_PORT": nil,
		"service grant NAME --repo CHECKOUT [--endpoint URL] [--approve DIGEST] [--replace]": {"service", "grant", "missing", "--repo", "missing"},
		"service revoke INSTANCE_ID BINDING":                                                 {"service", "revoke", id, "binding"},
		"service usage [NAME]":                                                               {"service", "usage"},
		"shell NAME":                                                                         nil,
		"forward NAME --project LABEL":                                                       {"forward", "box", "--project", "web"},
		"forward NAME --list":                                                                {"forward", "box", "--list"},
		"forward NAME --stop HANDLE":                                                         nil,
		"forward NAME --background LABEL HOST_PORT GUEST_PORT":                               {"forward", "missing", "--background", "web", "8080", "80"},
		"ssh-config NAME":                                                                    nil,
		"export NAME [--commits] [--artifacts] [--json]":                                     {"export", "missing"},
		"verify-export NAME GENERATION":                                                      {"verify-export", "box", gen},
		"provenance record TASK RUN.json GENERATION ARTIFACT_PATH":                           {"provenance", "record", "test", "missing.json", gen, "out"},
		"provenance find FILE":                                                               {"provenance", "find", "missing"},
		"fetch-artifact NAME GENERATION PATH DEST [--overwrite]":                             nil,
		"export NAME --patch":                                                                nil,
		"export-files NAME GENERATION":                                                       {"export-files", "box", gen},
		"junit NAME GENERATION PATH [NAME GENERATION PATH ...]":                              {"junit", "box", gen, "junit.xml"},
		"compare-junit TASK NAME GENERATION PATH [TASK NAME GENERATION PATH ...]":            {"compare-junit", "test", "box", gen, "junit.xml"},
		"compare-artifacts BEFORE_NAME BEFORE_GENERATION AFTER_NAME AFTER_GENERATION":        {"compare-artifacts", "box", gen, "box", gen},
		"compare-timings --before FILE --after FILE [--before FILE] [--after FILE]":          {"compare-timings", "--before", "missing.json", "--after", "missing.json"},
		"review NAME":                     nil,
		"exports NAME [--instance-id ID]": {"exports", "box"},
		"compare-exports LEFT_NAME LEFT_GENERATION RIGHT_NAME RIGHT_GENERATION":     nil,
		"inspect-checkpoint CHECKPOINT":                                             {"inspect-checkpoint", "missing"},
		"compare-checkpoints LEFT RIGHT":                                            {"compare-checkpoints", "missing", "other"},
		"review-packet create NAME GENERATION FILE [--artifact PATH ...]":           {"review-packet", "create", "box", gen, "packet.tar"},
		"review-packet verify FILE":                                                 {"review-packet", "verify", "missing.tar"},
		"stop NAME [--force]":                                                       nil,
		"start NAME [--image-sha256 ORIGINAL_SHA256]":                               nil,
		"start NAME --wait [--image-sha256 ORIGINAL_SHA256]":                        nil,
		"destroy NAME [--discard | --check [--json]]":                               {"destroy", "box", "--check"},
		"checkpoint NAME CHECKPOINT":                                                nil,
		"restore CHECKPOINT NAME":                                                   {"restore", "missing", "new"},
		"compact NAME":                                                              {"compact", "missing"},
		"grow NAME SIZE_GIB":                                                        {"grow", "missing", "20"},
		"resume-setup NAME [--retry-uncertain|--skip-uncertain]":                    nil,
		"idle NAME [DURATION|off]":                                                  {"idle", "box"},
		"list [--json] [--repo PATH] [--label KEY=VALUE] [--state running|stopped]": {"list"},
		"inspect NAME [--json]":                                                     {"inspect", "box"},
		"logs NAME [--source console|supervisor|android] [--tail LINES] [--follow]": nil,
		"wait NAME --id INSTANCE_ID --state ready|stopped --timeout DURATION":       {"wait", "box", "--id", id, "--state", "stopped", "--timeout", "1s"},
		"disk-usage": {"disk-usage"},
		"browse":     nil,
		"cleanup preview --older-than DURATION [--repo PATH] [--label KEY=VALUE]": {"cleanup", "preview", "--older-than", "1h"},
		"cleanup apply SELECTION.json":                                            {"cleanup", "apply", "missing.json"},
		"archive NAME FILE":                                                       nil,
		"verify-archive FILE":                                                     {"verify-archive", "missing.tar"},
		"import-archive FILE NAME":                                                {"import-archive", "missing.tar", "new"},
	}
	var lines []string
	for _, line := range strings.Split(usage, "\n") {
		if command, ok := strings.CutPrefix(line, "  karibako "); ok {
			lines = append(lines, command)
			if _, classified := contract[command]; !classified {
				t.Errorf("classify the new usage line %q in this test and docs/json-output.md", command)
			}
		}
	}
	for command := range contract {
		if !slices.Contains(lines, command) {
			t.Errorf("usage no longer contains %q", command)
		}
	}

	documented := documentedErrorCodes(t)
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
	samples := slices.Collect(func(yield func([]string) bool) {
		for _, args := range contract {
			if args != nil && !yield(args) {
				return
			}
		}
	})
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
	for _, args := range append(samples, []string{"version"}) {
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
