//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/workspace"
)

// outputSchemas are published in docs/schemas/v1. After changing one of these
// structs, run: go test ./cmd/karibako -run TestOutputSchemasMatchStructs -update
var outputSchemas = []struct {
	name, title string
	value       any
	stdout      bool // printed with printJSON, so it carries schema_version
}{
	{"list", "Output of karibako list --json", []listRow{}, true},
	{"inspect", "Output of karibako inspect NAME", instanceInspection{}, true},
	{"export", "Output of karibako export NAME --json", workspace.ExportResult{}, true},
	{"matrix", "Karibako matrix manifest", matrixManifest{}, true},
	{"run-receipt", "Karibako run receipt (run --receipt FILE)", runReceipt{}, false},
	{"karibako-lock", "Karibako project lock (karibako.lock.json)", projectLock{}, false},
	{"error", "Karibako error record (--error-format=json)", errorRecord{}, false},
}

func outputSchemaPath(name string) string {
	return filepath.Join("..", "..", "docs", "schemas", "v1", name+".schema.json")
}

func outputSchema(name, title string, value any, stdout bool) map[string]any {
	schema := jsonSchemaOf(reflect.TypeOf(value))
	if stdout {
		if schema["type"] == "array" {
			schema = map[string]any{"type": "object", "properties": map[string]any{"items": schema}, "required": []string{"items"}}
		}
		required, _ := schema["required"].([]string)
		schema["properties"].(map[string]any)["schema_version"] = map[string]any{"const": jsonSchemaVersion}
		schema["required"] = append([]string{"schema_version"}, required...)
	}
	properties := schema["properties"].(map[string]any)
	switch name {
	case "matrix", "karibako-lock":
		properties["version"].(map[string]any)["const"] = 1
	}
	schema["$schema"] = "http://json-schema.org/draft-07/schema#"
	schema["$id"] = "https://junzhengca.github.io/karibako/schemas/v1/" + name + ".schema.json"
	schema["title"] = title
	return schema
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	marshalers    = []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()}
	nullableKinds = []reflect.Kind{reflect.Pointer, reflect.Slice, reflect.Map}
)

// jsonSchemaOf follows encoding/json: field names come from json tags, and
// fields without omitempty or omitzero are always written.
func jsonSchemaOf(t reflect.Type) map[string]any {
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	for _, m := range marshalers {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			panic(t.String() + " has its own JSON encoding; describe it in jsonSchemaOf")
		}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return jsonSchemaOf(t.Elem())
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer", "minimum": 0}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": jsonSchemaOf(t.Elem())}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			break
		}
		return map[string]any{"type": "object", "additionalProperties": jsonSchemaOf(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		properties, required := map[string]any{}, []string{}
		structFields(t, properties, &required)
		schema := map[string]any{"type": "object", "properties": properties}
		if len(required) != 0 {
			schema["required"] = required
		}
		return schema
	}
	panic("unsupported JSON output type " + t.String())
}

// structFields adds direct fields before promoted ones, so an outer field hides an embedded one.
// shortcut: two embedded structs with the same field name at the same depth are not dropped as encoding/json does; handle that if an output struct ever has one.
func structFields(t reflect.Type, properties map[string]any, required *[]string) {
	var embedded []reflect.Type
	for i := range t.NumField() {
		field := t.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" && options == "" {
			continue
		}
		if field.Anonymous && name == "" {
			if ft := field.Type; ft.Kind() == reflect.Struct || (ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct) {
				embedded = append(embedded, ft)
				continue
			}
		}
		if !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if _, hidden := properties[name]; hidden {
			continue
		}
		opts := strings.Split(options, ",")
		if slices.Contains(opts, "string") {
			panic(t.String() + "." + field.Name + " uses the string option; describe it in jsonSchemaOf")
		}
		schema := jsonSchemaOf(field.Type)
		optional := slices.Contains(opts, "omitempty") || slices.Contains(opts, "omitzero")
		if !optional {
			*required = append(*required, name)
			if slices.Contains(nullableKinds, field.Type.Kind()) {
				schema["type"] = []string{schema["type"].(string), "null"}
			}
		}
		properties[name] = schema
	}
	for _, ft := range embedded {
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		structFields(ft, properties, required)
	}
}

func TestOutputSchemasMatchStructs(t *testing.T) {
	for _, s := range outputSchemas {
		data, err := json.MarshalIndent(outputSchema(s.name, s.title, s.value, s.stdout), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, '\n')
		path := outputSchemaPath(s.name)
		if *updateReference {
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), data) {
			t.Errorf("%s does not match the %T fields; run: go test ./cmd/karibako -run TestOutputSchemasMatchStructs -update", path, s.value)
		}
	}
}

// TestOutputSchemasAcceptEncodedStructs encodes each struct empty and with every
// field set, so each published property must appear in real output.
func TestOutputSchemasAcceptEncodedStructs(t *testing.T) {
	for _, s := range outputSchemas {
		schema := loadOutputSchema(t, s.name)
		zero := reflect.New(reflect.TypeOf(s.value)).Elem()
		zero.Set(reflect.ValueOf(s.value)) // list.go never prints a nil list
		full := reflect.New(zero.Type()).Elem()
		fillValue(full)
		for i, v := range []reflect.Value{zero, full} {
			if v.Kind() == reflect.Struct {
				// The format version field has a const.
				if f := v.FieldByName("Version"); f.IsValid() {
					f.SetInt(1)
				}
			}
			var out bytes.Buffer
			encode := jsonOut
			if s.stdout {
				encode = printJSON
			}
			if err := encode(&out, v.Interface()); err != nil {
				t.Fatal(err)
			}
			document := checkDocument(t, s.name, schema, out.Bytes())
			if i == 1 {
				for name := range schema["properties"].(map[string]any) {
					if _, ok := document[name]; !ok {
						t.Errorf("%s: property %s is never written: %s", s.name, name, out.Bytes())
					}
				}
			}
		}
	}
}

func TestOutputSchemasAcceptCommandOutputs(t *testing.T) {
	_, record := fakeSandbox(t)
	if err := os.WriteFile(record, []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef","labels":{"ticket":"1"},"cpus":2,"memory_mib":1024,"tasks":{"test":["go","test"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		schema string
		args   []string
	}{
		{"list", []string{"list", "--json"}},
		{"inspect", []string{"inspect", "box"}},
	} {
		var out bytes.Buffer
		if err := cli(context.Background(), tc.args, nil, &out, io.Discard); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		checkDocument(t, tc.schema, loadOutputSchema(t, tc.schema), out.Bytes())
	}

	var stderr bytes.Buffer
	runCLI(t.Context(), []string{"--error-format=json", "inspect", "missing"}, nil, io.Discard, &stderr)
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	checkDocument(t, "error", loadOutputSchema(t, "error"), []byte(lines[len(lines)-1]))

	root, repo := t.TempDir(), t.TempDir()
	t.Setenv("KARIBAKO_QEMU_DIR", filepath.Join(root, "missing-qemu"))
	if err := os.WriteFile(filepath.Join(repo, "karibako.toml"), []byte("[tasks.check]\nargv=['echo','ok']\nenv={MODE='ci'}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare Git fixture: %v\n%s", err, out)
		}
	}
	lock := filepath.Join(root, "karibako.lock.json")
	if err := cli(context.Background(), []string{"plan", "--repo", repo, "--write-lock", lock}, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	checkDocument(t, "karibako-lock", loadOutputSchema(t, "karibako-lock"), data)
}

func loadOutputSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(outputSchemaPath(name))
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	return schema
}

func checkDocument(t *testing.T, name string, schema map[string]any, data []byte) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		t.Fatalf("%s: %v: %s", name, err, data)
	}
	if err := validateJSON(schema, document, name); err != nil {
		t.Errorf("%v\n%s", err, data)
	}
	object, _ := document.(map[string]any)
	return object
}

// validateJSON checks the draft-07 keywords that jsonSchemaOf writes. Unlike
// JSON Schema, it rejects undeclared properties, so new output fields must be published.
func validateJSON(schema map[string]any, value any, at string) error {
	if want, ok := schema["const"]; ok && fmt.Sprint(want) != fmt.Sprint(value) {
		return fmt.Errorf("%s: %v is not %v", at, value, want)
	}
	if enum, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(enum, func(v any) bool { return fmt.Sprint(v) == fmt.Sprint(value) }) {
		return fmt.Errorf("%s: %v is not one of %v", at, value, enum)
	}
	if want, ok := schema["type"]; ok {
		types, _ := want.([]any)
		if name, ok := want.(string); ok {
			types = []any{name}
		}
		if !slices.ContainsFunc(types, func(v any) bool { return jsonTypeMatches(v.(string), value) }) {
			return fmt.Errorf("%s: %v is not %v", at, value, want)
		}
	}
	switch value := value.(type) {
	case map[string]any:
		properties, _ := schema["properties"].(map[string]any)
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if _, ok := value[name.(string)]; !ok {
				return fmt.Errorf("%s: missing %s", at, name)
			}
		}
		for name, item := range value {
			sub, ok := properties[name].(map[string]any)
			if !ok {
				sub, ok = schema["additionalProperties"].(map[string]any)
			}
			if !ok {
				return fmt.Errorf("%s: %s is not in the schema", at, name)
			}
			if err := validateJSON(sub, item, at+"."+name); err != nil {
				return err
			}
		}
	case []any:
		items, _ := schema["items"].(map[string]any)
		for i, item := range value {
			if err := validateJSON(items, item, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonTypeMatches(name string, value any) bool {
	switch value := value.(type) {
	case nil:
		return name == "null"
	case bool:
		return name == "boolean"
	case string:
		return name == "string"
	case json.Number:
		_, err := value.Int64()
		return name == "number" || (name == "integer" && err == nil)
	case map[string]any:
		return name == "object"
	case []any:
		return name == "array"
	}
	return false
}

// fillValue sets every exported field, map, slice, and pointer to a non-empty value.
func fillValue(v reflect.Value) {
	if v.Type() == timeType {
		v.Set(reflect.ValueOf(time.Unix(1, 0).UTC()))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem())
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(s.Index(0))
		v.Set(s)
	case reflect.Map:
		key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillValue(key)
		fillValue(elem)
		m := reflect.MakeMap(v.Type())
		m.SetMapIndex(key, elem)
		v.Set(m)
	case reflect.Struct:
		for i := range v.NumField() {
			if field := v.Type().Field(i); field.IsExported() || field.Anonymous {
				fillValue(v.Field(i))
			}
		}
	}
}
