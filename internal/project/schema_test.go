package project

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// Run `KARIBAKO_UPDATE_REFERENCE=1 go test ./internal/project -run Reference`
// to rewrite the published schemas and reference after changing a key.
var updateReference = os.Getenv("KARIBAKO_UPDATE_REFERENCE") != ""

func checkGenerated(t *testing.T, path string, want []byte) {
	t.Helper()
	if updateReference {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Errorf("%s is out of date: run KARIBAKO_UPDATE_REFERENCE=1 go test ./internal/project -run Reference", path)
	}
}

func TestReferenceSchemasMatchStructs(t *testing.T) {
	for _, file := range SchemaFiles {
		schema, err := Schema(file)
		if err != nil {
			t.Fatal(err)
		}
		checkGenerated(t, filepath.Join("..", "..", "docs", "schemas", SchemaName(file)), schema)
	}
}

func TestReferenceDocumentsEveryKey(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "configuration.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, file := range SchemaFiles {
		_, entries, err := generateSchema(file)
		if err != nil {
			t.Fatal(err)
		}
		listed := make([]string, len(entries))
		for i, entry := range entries {
			listed[i] = entry.key
			var example map[string]any
			if err := toml.Unmarshal([]byte(entry.doc.example), &example); err != nil {
				t.Errorf("%s %s example: %v", file, entry.key, err)
			}
		}
		if unused := slices.DeleteFunc(slices.Sorted(maps.Keys(keyDocs[file])), func(key string) bool { return slices.Contains(listed, key) }); len(unused) != 0 {
			t.Errorf("%s reference entries without a key: %v", file, unused)
		}
		begin, end := "<!-- reference:"+file+" -->\n", "<!-- /reference -->"
		before, rest, ok := strings.Cut(text, begin)
		_, after, ok2 := strings.Cut(rest, end)
		if !ok || !ok2 {
			t.Fatalf("%s needs %q and %q markers", path, begin, end)
		}
		text = before + begin + referenceMarkdown(entries) + end + after
	}
	checkGenerated(t, path, []byte(text))
}

func referenceMarkdown(entries []referenceEntry) string {
	slices.SortFunc(entries, func(a, b referenceEntry) int { return strings.Compare(a.key, b.key) })
	var b strings.Builder
	for _, entry := range entries {
		doc := entry.doc
		def := "unset"
		if doc.required {
			def = "required"
		} else if doc.def != "" {
			def = doc.def
		}
		var allowed []string
		for _, value := range doc.enum {
			allowed = append(allowed, "`"+value+"`")
		}
		if doc.pattern != "" {
			match := "matches"
			if strings.HasPrefix(entry.kind, "table") {
				match = "keys match"
			}
			allowed = append(allowed, match+" `"+doc.pattern+"`")
		}
		switch len(doc.bounds) {
		case 1:
			allowed = append(allowed, "at least "+strconv.Itoa(doc.bounds[0]))
		case 2:
			allowed = append(allowed, strconv.Itoa(doc.bounds[0])+" to "+strconv.Itoa(doc.bounds[1]))
		}
		if len(allowed) == 0 {
			allowed = []string{"any " + entry.kind}
		}
		stability := "stable in 1.x"
		if doc.experimental {
			stability = "**experimental**"
		}
		b.WriteString("### `" + entry.key + "`\n\n" + doc.text + "\n\n")
		b.WriteString("- Type: " + entry.kind + "\n- Default: " + def + "\n- Allowed values: " + strings.Join(allowed, ", ") + "\n- Stability: " + stability + "\n\n")
		b.WriteString("```toml\n" + doc.example + "\n```\n\n")
	}
	return b.String()
}

func TestTaskTableMatchesParser(t *testing.T) {
	typ := reflect.TypeFor[taskTable]()
	for i := range typ.NumField() {
		key := typ.Field(i).Tag.Get("toml")
		_, _, err := parseTasks(map[string]any{"t": map[string]any{"argv": []any{"true"}, key: 1}})
		if err != nil && strings.Contains(err.Error(), "unknown field") {
			t.Errorf("parseTasks rejects documented task key %q", key)
		}
	}
	if _, _, err := parseTasks(map[string]any{"t": map[string]any{"argv": []any{"true"}, "shell": 1}}); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("parseTasks accepted an undocumented key: %v", err)
	}
}
