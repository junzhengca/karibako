package project

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/task"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Diagnostic is one problem found in a project manifest.
type Diagnostic struct {
	Key     string `json:"key,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message"`
}

func (d Diagnostic) String() string {
	var b strings.Builder
	if d.Line > 0 {
		fmt.Fprintf(&b, "%d:", d.Line)
		if d.Column > 0 {
			fmt.Fprintf(&b, "%d:", d.Column)
		}
		b.WriteString(" ")
	}
	if d.Key != "" {
		b.WriteString(d.Key + ": ")
	}
	return b.String() + d.Message
}

// ValidateManifestFile reads a karibako.toml and returns every problem in it.
func ValidateManifestFile(path string) ([]Diagnostic, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readManifestDataAt(root, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return ValidateManifest(data), nil
}

// ValidateManifest checks syntax, keys, types, guest settings, resources,
// hooks, tasks, task dependencies, and profiles. It reads no other file and
// skips the checks that need this host: service grants, installed packs, and
// Windows image aliases.
func ValidateManifest(data []byte) []Diagnostic {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return []Diagnostic{decodeDiagnostic(err)}
	}
	v := validator{lines: keyLines(data), seen: map[string]bool{}}

	// Decode each top-level key on its own so one type error hides no others.
	var m manifest
	mv := reflect.ValueOf(&m).Elem()
	known := map[string]bool{}
	for i := range mv.NumField() {
		field := mv.Type().Field(i)
		name := field.Tag.Get("toml")
		known[name] = true
		if _, ok := doc[name]; !ok {
			continue
		}
		part := reflect.New(reflect.StructOf([]reflect.StructField{field}))
		err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(part.Interface())
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			for _, e := range strict.Errors {
				if key := e.Key(); len(key) > 0 && key[0] == name {
					d := decodeDiagnostic(&e)
					d.Message = "unknown key"
					v.diags = append(v.diags, d)
				}
			}
			err = nil
		}
		if err != nil {
			d := decodeDiagnostic(err)
			if d.Key == "" {
				d.Key = v.keyAt(d.Line, d.Column)
			}
			v.diags = append(v.diags, d)
			continue
		}
		mv.Field(i).Set(part.Elem().Field(0))
	}
	for _, key := range slices.Sorted(maps.Keys(doc)) {
		if !known[key] {
			v.add(key, errors.New("unknown key"))
		}
	}

	baseErr := settingsError(m, "")
	if baseErr != nil {
		// Config.Validate names the keys only in its message.
		key := "guest"
		if msg := baseErr.Error(); strings.Contains(msg, "resources require") {
			key = "resources"
		} else if strings.Contains(msg, "forward") {
			key = "forwards"
		}
		v.add(key, baseErr)
	}
	if err := m.Limits.validate(); err != nil {
		v.add("limits", err)
	}
	for i, argv := range m.Hooks.Setup {
		if !validArgv(argv) {
			v.add("hooks.setup", fmt.Errorf("invalid argv for guest setup hook %d", i+1))
		}
	}
	base := make(map[string]parsedTask, len(m.Tasks))
	for _, name := range slices.Sorted(maps.Keys(m.Tasks)) {
		base[name] = v.task("tasks.", name, m.Tasks[name])
	}
	v.order(base, func(task string) string { return "tasks." + task }, "")
	for _, name := range slices.Sorted(maps.Keys(m.Profiles)) {
		prefix := "profiles." + name
		// Report only the problems that the profile adds to the base settings.
		if err := settingsError(m, name); err != nil && (baseErr == nil || err.Error() != baseErr.Error()) {
			v.add(prefix+".resources", fmt.Errorf("profile %q: %w", name, err))
		}
		own := m.Profiles[name].Tasks
		tasks := make(map[string]parsedTask, len(base)+len(own))
		maps.Copy(tasks, base)
		for task, raw := range own {
			tasks[task] = v.task(prefix+".tasks.", task, raw)
		}
		v.order(tasks, func(task string) string {
			if _, ok := own[task]; ok {
				return prefix + ".tasks." + task
			}
			return "tasks." + task
		}, fmt.Sprintf("profile %q: ", name))
	}
	slices.SortStableFunc(v.diags, func(a, b Diagnostic) int { return a.Line - b.Line })
	return v.diags
}

// keyAt returns the longest key that starts on line before column.
func (v *validator) keyAt(line, column int) string {
	var found string
	for key, at := range v.lines {
		if at[0] == line && at[1] < column && len(key) > len(found) {
			found = key
		}
	}
	return found
}

// settingsError checks the guest, resources, and forwards with a profile applied.
func settingsError(m manifest, profile string) error {
	guestOS := m.Guest.OS
	if guestOS == "" {
		guestOS = GuestLinux
	}
	cfg := DefaultConfig(guestOS)
	cfg.Guest, cfg.Forwards = m.Guest, m.Forwards
	if _, err := cfg.applyProfile(m, profile); err != nil {
		return err
	}
	return cfg.validate(true)
}

type validator struct {
	lines map[string][2]int
	seen  map[string]bool
	diags []Diagnostic
}

func (v *validator) add(key string, err error) {
	if v.seen[key+"\x00"+err.Error()] {
		return
	}
	v.seen[key+"\x00"+err.Error()] = true
	pos := v.lines[key]
	for k := key; pos[0] == 0 && strings.Contains(k, "."); {
		k = k[:strings.LastIndex(k, ".")]
		pos = v.lines[k]
	}
	v.diags = append(v.diags, Diagnostic{Key: key, Line: pos[0], Column: pos[1], Message: err.Error()})
}

type parsedTask struct {
	argv  []string
	needs []string
}

func (v *validator) task(prefix, name string, raw any) parsedTask {
	argv, settings, err := parseTask(name, raw)
	if err != nil {
		v.add(prefix+name, err)
	}
	return parsedTask{argv, settings.Needs}
}

// order reports unknown dependencies and cycles. A task that failed to parse
// still counts as declared so it causes no second error.
func (v *validator) order(parsed map[string]parsedTask, keyOf func(string) string, context string) {
	tasks := make(map[string][]string, len(parsed))
	needs := make(map[string][]string)
	for name, t := range parsed {
		tasks[name] = t.argv
		if len(t.needs) != 0 {
			needs[name] = t.needs
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tasks)) {
		_, err := task.Order(tasks, needs, []string{name})
		if err == nil {
			continue
		}
		seen := err.Error()
		if cycle, ok := strings.CutPrefix(seen, "task dependency cycle: "); ok {
			// Each member of a cycle reports it from a different start.
			members := strings.Split(cycle, " -> ")
			members = members[:len(members)-1]
			slices.Sort(members)
			seen = "cycle " + strings.Join(members, " ")
		}
		if !v.seen[seen] {
			v.seen[seen] = true
			v.add(keyOf(name)+".needs", fmt.Errorf("%s%w", context, err))
		}
	}
}

func decodeDiagnostic(err error) Diagnostic {
	var de *toml.DecodeError
	if !errors.As(err, &de) {
		return Diagnostic{Message: err.Error()}
	}
	line, column := de.Position()
	return Diagnostic{Key: strings.Join(de.Key(), "."), Line: line, Column: column, Message: strings.TrimPrefix(de.Error(), "toml: ")}
}

// keyLines maps each dotted key path to the line and column where it first
// appears, including table headers and keys inside inline tables.
func keyLines(data []byte) map[string][2]int {
	lines := map[string][2]int{}
	p := unstable.Parser{}
	p.Reset(data)
	var walk func(prefix []string, keys unstable.Iterator, value *unstable.Node)
	walk = func(prefix []string, keys unstable.Iterator, value *unstable.Node) {
		path := slices.Clone(prefix)
		for keys.Next() {
			key := keys.Node()
			path = append(path, string(key.Data))
			if name := strings.Join(path, "."); lines[name] == [2]int{} {
				at := p.Shape(key.Raw).Start
				lines[name] = [2]int{at.Line, at.Column}
			}
		}
		if value != nil && value.Kind == unstable.InlineTable {
			for children := value.Children(); children.Next(); {
				kv := children.Node()
				walk(path, kv.Key(), kv.Value())
			}
		}
	}
	var table []string
	for p.NextExpression() {
		e := p.Expression()
		switch e.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = nil
			for keys := e.Key(); keys.Next(); {
				table = append(table, string(keys.Node().Data))
			}
			walk(nil, e.Key(), nil)
		case unstable.KeyValue:
			walk(table, e.Key(), e.Value())
		}
	}
	return lines
}
