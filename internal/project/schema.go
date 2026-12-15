package project

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// keyDoc is the reference entry for one TOML key. The JSON Schemas and
// docs/configuration.md are generated from these entries and the structs.
type keyDoc struct {
	text, def, example string
	enum               []string
	pattern            string // string values, or key names of a table
	bounds             []int  // minimum[, maximum]
	required           bool
	experimental       bool
}

// taskTable lists the keys parseTasks accepts in a task table.
type taskTable struct {
	Argv    []string          `toml:"argv"`
	CWD     string            `toml:"cwd"`
	Env     map[string]string `toml:"env"`
	Timeout string            `toml:"timeout"`
	Needs   []string          `toml:"needs"`
}

type hostLimits struct {
	MemoryMiB      int64 `toml:"memory_budget_mib"`
	MaxTransferMiB int   `toml:"max_transfer_mib"`
	MaxExpandedMiB int   `toml:"max_expanded_mib"`
	MaxEntries     int   `toml:"max_entries"`
	// MaxArtifactsMiB caps every project's artifact quota, unlike the max_* import ceilings.
	MaxArtifactsMiB int `toml:"max_artifacts_mib"`
}

// SchemaFiles lists the TOML files with a published JSON Schema.
var SchemaFiles = []string{"karibako.toml", "config.toml", "limits.toml"}

var schemaRoots = map[string]struct {
	title string
	root  reflect.Type
}{
	"karibako.toml": {"Karibako project manifest (karibako.toml)", reflect.TypeFor[manifest]()},
	"config.toml":   {"Karibako host grants (KARIBAKO_HOME/config.toml)", reflect.TypeFor[hostGrants]()},
	"limits.toml":   {"Karibako host limits (KARIBAKO_HOME/limits.toml)", reflect.TypeFor[hostLimits]()},
}

const schemaBase = "https://junzhengca.github.io/karibako/schemas/"

// SchemaName returns the published file name, such as karibako.schema.json.
func SchemaName(file string) string {
	return strings.TrimSuffix(file, ".toml") + ".schema.json"
}

// Schema returns the JSON Schema for one of SchemaFiles.
func Schema(file string) ([]byte, error) {
	schema, _, err := generateSchema(file)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(schema, "", "  ")
	return append(data, '\n'), err
}

type referenceEntry struct {
	key, kind string
	doc       keyDoc
}

func generateSchema(file string) (map[string]any, []referenceEntry, error) {
	root, ok := schemaRoots[file]
	if !ok {
		return nil, nil, fmt.Errorf("no schema for %s", file)
	}
	w := schemaWalker{docs: keyDocs[file], seen: map[string]bool{}}
	schema, err := w.value(root.root, "")
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	schema["$schema"] = "http://json-schema.org/draft-07/schema#"
	schema["$id"] = schemaBase + SchemaName(file)
	schema["title"] = root.title
	return schema, w.entries, nil
}

type schemaWalker struct {
	docs    map[string]keyDoc
	seen    map[string]bool
	entries []referenceEntry
}

func (w *schemaWalker) value(t reflect.Type, path string) (map[string]any, error) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}, nil
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer"}, nil
	case reflect.Bool:
		return map[string]any{"type": "boolean"}, nil
	case reflect.Slice:
		items, err := w.value(t.Elem(), path)
		return map[string]any{"type": "array", "items": items}, err
	case reflect.Map:
		values, err := w.key(t.Elem(), path+".<name>")
		return map[string]any{"type": "object", "additionalProperties": values}, err
	case reflect.Interface:
		// Only task values are decoded untyped: an argv array or a task table.
		if !strings.HasSuffix(path, "tasks.<name>") {
			break
		}
		argv, err := w.value(reflect.TypeFor[[]string](), path)
		if err != nil {
			return nil, err
		}
		table, err := w.value(reflect.TypeFor[taskTable](), path)
		return map[string]any{"anyOf": []any{argv, table}}, err
	case reflect.Struct:
		properties := map[string]any{}
		var required []string
		if err := w.fields(t, path, properties, &required); err != nil {
			return nil, err
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
		if len(required) != 0 {
			schema["required"] = required
		}
		return schema, nil
	}
	return nil, fmt.Errorf("%s: unsupported Go type %s", path, t)
}

func (w *schemaWalker) fields(t reflect.Type, path string, properties map[string]any, required *[]string) error {
	for i := range t.NumField() {
		field := t.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
		if field.Anonymous && name == "" {
			if err := w.fields(field.Type, path, properties, required); err != nil {
				return err
			}
			continue
		}
		if name == "" || name == "-" {
			continue
		}
		key := strings.TrimPrefix(path+"."+name, ".")
		schema, err := w.key(field.Type, key)
		if err != nil {
			return err
		}
		properties[name] = schema
		if w.lookup(key).required {
			*required = append(*required, name)
		}
	}
	return nil
}

// lookup lets profile tables share the entries of the keys they override.
func (w *schemaWalker) lookup(key string) keyDoc {
	if doc, ok := w.docs[key]; ok {
		return doc
	}
	return w.docs[strings.TrimPrefix(key, "profiles.<name>.")]
}

func (w *schemaWalker) key(t reflect.Type, key string) (map[string]any, error) {
	if _, ok := w.docs[key]; !ok {
		if _, shared := w.docs[strings.TrimPrefix(key, "profiles.<name>.")]; !shared {
			return nil, fmt.Errorf("%s has no reference entry", key)
		}
	}
	doc := w.lookup(key)
	if _, own := w.docs[key]; own && !w.seen[key] {
		w.seen[key] = true
		w.entries = append(w.entries, referenceEntry{key: key, kind: typeName(t), doc: doc})
	}
	schema, err := w.value(t, key)
	if err != nil {
		return nil, err
	}
	description := doc.text
	if doc.def != "" {
		description += " Default: " + doc.def + "."
	}
	if doc.experimental {
		description = "Experimental. " + description
		schema["x-karibako-stability"] = "experimental"
	}
	schema["description"] = description
	target := schema // enum and pattern constrain the elements of an array
	if items, ok := schema["items"].(map[string]any); ok {
		target = items
	}
	if len(doc.enum) != 0 {
		target["enum"] = doc.enum
	}
	if doc.pattern != "" {
		if target["type"] == "object" {
			target["propertyNames"] = map[string]any{"pattern": doc.pattern}
		} else {
			target["pattern"] = doc.pattern
		}
	}
	if len(doc.bounds) > 0 {
		schema["minimum"] = doc.bounds[0]
	}
	if len(doc.bounds) > 1 {
		schema["maximum"] = doc.bounds[1]
	}
	return schema, nil
}

func typeName(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int64:
		return "integer"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Struct {
			return "array of tables"
		}
		return "array of " + plural(typeName(t.Elem()))
	case reflect.Map:
		if t.Elem().Kind() == reflect.Interface {
			return "table of tasks"
		}
		return "table of " + plural(typeName(t.Elem()))
	case reflect.Interface:
		return "array of strings or table"
	}
	return "table"
}

func plural(kind string) string {
	if rest, ok := strings.CutPrefix(kind, "array"); ok {
		return "arrays" + rest
	}
	return kind + "s"
}

var (
	argvExample  = `["go", "test", "./..."]`
	toolVersion  = `^v?[0-9]+(\.[0-9]+){0,2}$`
	envName      = `^[A-Za-z_][A-Za-z0-9_]*$`
	serviceKinds = []string{"http", "bazel-http", "go-proxy", "pypi-cache", AndroidEmulator, IOSSimulator}
	httpMethods  = []string{"GET", "HEAD", "POST"}
)

var keyDocs = map[string]map[string]keyDoc{
	"karibako.toml": {
		"forwards": {text: "Named guest ports. `karibako forward NAME --project KEY` opens one on a host loopback port.",
			example: "[forwards]\nweb = 3000", pattern: serviceName.String()},
		"forwards.<name>": {text: "Guest port for this named forward.", example: "web = 3000", bounds: []int{1, 65535}},
		"guest":           {text: "Guest operating system and base image.", example: "[guest]\ndistro = \"ubuntu\""},
		"guest.os": {text: "Guest operating system. Windows guests need a Windows host.", def: "`linux`",
			example: `os = "windows"`, enum: []string{GuestLinux, GuestWindows}},
		"guest.distro": {text: "Curated Linux image, or `custom` for your own image. Linux only.", def: "`alpine`",
			example: `distro = "ubuntu"`, enum: []string{"alpine", "ubuntu", "debian", "custom"}},
		"guest.image": {text: "Filename of a `.qcow2` base image in `KARIBAKO_HOME/images`. Required for Windows unless `image_alias` is set. For a custom Linux image, set exactly one of `image` or `url`.",
			example: `image = "windows-eval.qcow2"`},
		"guest.url": {text: "HTTPS URL of a custom Linux base image, without credentials or a fragment. Fetch it with `karibako image pull`.",
			example: `url = "https://example.com/my-linux.qcow2"`},
		"guest.sha256": {text: "SHA-256 of the base image. Required with `image` or `url`.",
			example: `sha256 = "<64 hex digits>"`, pattern: sha256Hex.String()},
		"guest.image_alias": {text: "Name of a Windows base image in `KARIBAKO_HOME/windows-images.toml`. Replaces `image` and `sha256`.",
			example: `image_alias = "dotnet-lts"`, pattern: windowsImageAlias.String()},
		"guest.firmware": {text: "Firmware to boot the image with. arm64 Linux guests require `uefi`.",
			def: "`bios` for x86-64 Linux, `uefi` for arm64 and Windows", example: `firmware = "uefi"`, enum: []string{FirmwareBIOS, FirmwareUEFI}},
		"guest.init": {text: "Init system of a Linux guest. Curated images accept only their own init system.",
			def: "`openrc` for Alpine, `systemd` otherwise", example: `init = "openrc"`, enum: []string{"openrc", "systemd", "custom"}},
		"guest.service_setup": {text: "Shell script that guest root runs to start SSH and the guest bridge. Required when `init = \"custom\"` and rejected otherwise.",
			example: `service_setup = "sh /opt/start-services.sh"`, experimental: true},
		"guest.bootstrap": {text: "Shell script that guest root runs once in a custom Linux image before Karibako sets up the agent account, SSH, and the bridge.",
			example: `bootstrap = "sh /opt/prepare-guest.sh"`},
		"guest.compatibility": {text: "Properties of a custom image that pack requirements are checked against.",
			example: "[guest.compatibility]\nlibc = \"glibc\"", experimental: true},
		"guest.compatibility.libc": {text: "libc family of the custom image.", example: `libc = "glibc"`, pattern: validName.String(), experimental: true},
		"guest.compatibility.tools": {text: "Installed tool versions, by tool name.", example: "[guest.compatibility.tools]\ngit = \"2.43.0\"",
			pattern: validName.String(), experimental: true},
		"guest.compatibility.tools.<name>": {text: "Version with one to three numeric components, optionally prefixed with `v`.",
			example: `git = "2.43.0"`, pattern: toolVersion, experimental: true},
		"hooks": {text: "Commands that run once as `agent` after the workspace is imported.", example: "[hooks]\nsetup = [[\"sh\", \"scripts/prepare.sh\"]]"},
		"hooks.setup": {text: "Setup commands in order, each an argv array. A failing hook leaves the sandbox running for inspection.",
			example: `setup = [["sh", "scripts/prepare.sh"]]`},
		"packs": {text: "Installed guest packs to deliver, pinned by recipe digest.",
			example: "[[packs]]\nname = \"go\"\nversion = \"1.27.4\"\nsha256 = \"<SHA-256 of pack.toml>\"", experimental: true},
		"packs.name":    {text: "Pack name in `KARIBAKO_HOME/packs`.", example: `name = "go"`, pattern: validName.String(), required: true, experimental: true},
		"packs.version": {text: "Installed pack version.", example: `version = "1.27.4"`, pattern: validVersion.String(), required: true, experimental: true},
		"packs.sha256": {text: "SHA-256 of the installed `pack.toml`, printed by `karibako pack install`.",
			example: `sha256 = "<64 hex digits>"`, pattern: sha256Hex.String(), required: true, experimental: true},
		"packs.components": {text: "Recipe components to install. Omit to use the recipe's defaults.",
			example: `components = ["compiler"]`, pattern: validName.String(), experimental: true},
		"profiles": {text: "Named variants selected with `--profile`. Each overrides the resources and tasks it declares.",
			example: "[profiles.quick.resources]\nmemory_mib = 512"},
		"profiles.<name>": {text: "One profile.", example: "[profiles.quick]"},
		"profiles.<name>.resources": {text: "Resource values that replace `[resources]`. Keys are the same as in `[resources]`.",
			example: "[profiles.quick.resources]\nvcpus = 1"},
		"profiles.<name>.tasks": {text: "Tasks that replace project tasks with the same name. Values are the same as in `[tasks]`.",
			example: "[profiles.quick.tasks]\ntest = [\"sh\", \"scripts/test.sh\", \"smoke\"]"},
		"resources":            {text: "VM size. Command-line flags take precedence.", example: "[resources]\nvcpus = 4"},
		"resources.vcpus":      {text: "Virtual CPUs. Linux allows 1–32, Windows 2–32.", def: "`2` (Linux), `4` (Windows)", example: "vcpus = 4", bounds: []int{1, 32}},
		"resources.memory_mib": {text: "Memory in MiB. Linux allows 512–65536, Windows 2048–65536.", def: "`1024` (Linux), `4096` (Windows)", example: "memory_mib = 2048", bounds: []int{512, 65536}},
		"resources.disk_gib":   {text: "Root disk size in GiB. Linux allows 2–128, Windows 20–128.", def: "`12` (Linux), `64` (Windows)", example: "disk_gib = 20", bounds: []int{2, 128}},
		"services": {text: "Host services the sandbox requests. Each needs a matching grant in the host's `config.toml`.",
			example: "[[services]]\nname = \"bazel-cache\"\nkind = \"bazel-http\"\nport = 9092\nmethods = [\"GET\", \"HEAD\"]"},
		"services.name": {text: "Service name, matching the grant.", example: `name = "bazel-cache"`, pattern: serviceName.String(), required: true},
		"services.kind": {text: "Service type. `android-emulator` and `ios-simulator` are experimental.",
			example: `kind = "http"`, enum: serviceKinds, required: true},
		"services.port": {text: "Guest loopback port.", example: "port = 9092", bounds: []int{1024, 65535}, required: true},
		"services.methods": {text: "HTTP methods the guest may use. `POST` is only for `http` services. Omit for device services.",
			example: `methods = ["GET", "HEAD"]`, enum: httpMethods},
		"services.image": {text: "Android SDK system image (x86_64). Android emulators only.",
			example: `image = "system-images;android-35;default;x86_64"`, pattern: androidImage.String(), experimental: true},
		"services.runtime": {text: "Simulator runtime identifier. iOS simulators only.",
			example: `runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"`, pattern: iosRuntime.String(), experimental: true},
		"services.device_type": {text: "Simulator device type identifier. iOS simulators only.",
			example: `device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"`, pattern: iosDevice.String(), experimental: true},
		"limits": {text: "Workspace import limits and the export artifact quota. `karibako plan` measures the import against the import limits. Import values above the default need a matching maximum in the host's `limits.toml`.",
			example: "[limits]\ntransfer_mib = 1024"},
		"limits.transfer_mib": {text: "Largest Git pack, snapshot archive, LFS archive, or bundle sent to the guest, in MiB. Up to `max_transfer_mib` in `limits.toml`.",
			def: "`256`", example: "transfer_mib = 1024", bounds: []int{1}},
		"limits.expanded_mib": {text: "Largest total file size of a snapshot or of approved untracked files, in MiB. Up to `max_expanded_mib` in `limits.toml`.",
			def: "`512`", example: "expanded_mib = 2048", bounds: []int{1}},
		"limits.artifacts_mib": {text: "Largest `/artifacts` directory, in MiB, that `karibako export` copies to the host. Export measures the directory in the guest first and refuses a larger one. Values above the host's `max_artifacts_mib` are capped to it.",
			def: "the host's `max_artifacts_mib`", example: "artifacts_mib = 64", bounds: []int{1, MaxArtifactsMiB}},
		"limits.entries": {text: "Most files and directories in a snapshot import. Up to `max_entries` in `limits.toml`.",
			def: "`10000`", example: "entries = 50000", bounds: []int{1}},
		"tasks": {text: "Named commands for `karibako task NAME TASK`, run from the workspace root.",
			example: "[tasks]\ntest = [\"go\", \"test\", \"./...\"]", pattern: validName.String()},
		"tasks.<name>":      {text: "An argv array, or a table with `argv` and optional settings.", example: "test = " + argvExample},
		"tasks.<name>.argv": {text: "Command and arguments.", example: "argv = " + argvExample, required: true},
		"tasks.<name>.cwd":  {text: "Working directory relative to the workspace.", def: "`.`", example: `cwd = "packages/api"`},
		"tasks.<name>.env": {text: "Literal, nonsecret environment variables for the task. Values are not expanded.",
			example: "[tasks.test.env]\nBUILD_MODE = \"local\"", pattern: envName},
		"tasks.<name>.env.<name>": {text: "Value of the environment variable.", example: `BUILD_MODE = "local"`},
		"tasks.<name>.timeout": {text: "Positive Go duration. When it expires, the task is stopped with exit code 124.",
			def: "no limit", example: `timeout = "30s"`},
		"tasks.<name>.needs": {text: "Tasks that run first, once per invocation.", example: `needs = ["build"]`, pattern: validName.String()},
	},
	"config.toml": {
		"policy": {text: "Absolute path of a team policy TOML file outside every checkout. `create`, `run`, `start`, `matrix`, `replay`, `reproduce`, `restore`, and `plan` check it unless `--policy` selects another file.",
			example: `policy = "/etc/karibako/team-policy.toml"`},
		"grants": {text: "Host services granted to one checkout each. Keep this file outside every checkout.",
			example: "[[grants]]\nrepo = \"/home/me/src/app\"\nname = \"bazel-cache\"\nkind = \"bazel-http\"\nport = 9092\nmethods = [\"GET\", \"HEAD\"]\nendpoint = \"http://127.0.0.1:8080/cache\""},
		"grants.repo": {text: "Absolute path of the checkout this grant applies to.", example: `repo = "/home/me/src/app"`, required: true},
		"grants.name": {text: "Service name the project requests.", example: `name = "bazel-cache"`, pattern: serviceName.String(), required: true},
		"grants.kind": {text: "Service type. Must match the request. `android-emulator` and `ios-simulator` are experimental.",
			example: `kind = "bazel-http"`, enum: serviceKinds, required: true},
		"grants.port": {text: "Guest loopback port. Must match the request.", example: "port = 9092", bounds: []int{1024, 65535}, required: true},
		"grants.methods": {text: "HTTP methods allowed. Requested methods must be a subset. `POST` is only for `http` services.",
			example: `methods = ["GET", "HEAD"]`, enum: httpMethods},
		"grants.endpoint": {text: "Fixed HTTP(S) upstream URL without credentials, query, or fragment. Not used by device services.",
			example: `endpoint = "http://127.0.0.1:8080/cache"`},
		"grants.image": {text: "Android SDK system image. Must match the request.",
			example: `image = "system-images;android-35;default;x86_64"`, pattern: androidImage.String(), experimental: true},
		"grants.runtime": {text: "iOS simulator runtime. Must match the request.",
			example: `runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"`, pattern: iosRuntime.String(), experimental: true},
		"grants.device_type": {text: "iOS simulator device type. Must match the request.",
			example: `device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"`, pattern: iosDevice.String(), experimental: true},
		"grants.ssh_host": {text: "OpenSSH alias of the Mac that runs the iOS simulator. Omit when Karibako runs on that Mac.",
			example: `ssh_host = "karibako-build-mac"`, pattern: sshAlias.String(), experimental: true},
		"grants.simulator_template": {text: "UUID of a clean simulator to clone for each sandbox.",
			example: `simulator_template = "<simulator UUID>"`, experimental: true},
		"grants.expires_at": {text: "UTC deadline in RFC 3339 format, after which requests are denied.",
			def: "no expiry", example: `expires_at = "2031-01-02T15:04:05Z"`},
		"grants.request_limit": {text: "Calls allowed per `request_window` for each sandbox. Set together with `request_window`.",
			def: "no limit", example: "request_limit = 20", bounds: []int{1}, experimental: true},
		"grants.request_window": {text: "Go duration of each fixed UTC window for `request_limit`.",
			def: "no limit", example: `request_window = "1m"`, experimental: true},
		"grants.allow_link_local": {text: "Permit an `endpoint` that is or resolves to a link-local (including `169.254.0.0/16` cloud metadata), `fd00:ec2::254`, or unspecified address. The broker checks every resolved address when it connects.",
			def: "`false`", example: "allow_link_local = true"},
	},
	"limits.toml": {
		"memory_budget_mib": {text: "Cap on the total configured memory of starting and running sandboxes in this `KARIBAKO_HOME`. `0` means unlimited.",
			def: "`0`", example: "memory_budget_mib = 8192", bounds: []int{0}},
		"max_transfer_mib": {text: "Highest `limits.transfer_mib` a project may request. Values below the default have no effect.",
			def: "`256`", example: "max_transfer_mib = 2048", bounds: []int{0}},
		"max_expanded_mib": {text: "Highest `limits.expanded_mib` a project may request. Values below the default have no effect.",
			def: "`512`", example: "max_expanded_mib = 4096", bounds: []int{0}},
		"max_entries": {text: "Highest `limits.entries` a project may request. Values below the default have no effect.",
			def: "`10000`", example: "max_entries = 100000", bounds: []int{0}},
		"max_artifacts_mib": {text: "Cap on the `/artifacts` size each export copies into this `KARIBAKO_HOME`. A project's `limits.artifacts_mib` can lower it but not raise it.",
			def: "`256`", example: "max_artifacts_mib = 128", bounds: []int{1, MaxArtifactsMiB}},
	},
}
