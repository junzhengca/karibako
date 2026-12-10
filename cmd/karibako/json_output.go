//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/junzhengca/karibako/internal/clierr"
)

// jsonSchemaVersion is the major version of the stdout JSON contract in docs/json-output.md.
// Adding fields keeps it; removing or renaming a field or error code needs a new major version.
const jsonSchemaVersion = 1

// jsonCommands accept --json anywhere before "--" and then print one JSON document.
// The other reporting commands (doctor, list, check, export, image, pack, task, forward, destroy) cut --json themselves.
var jsonCommands = map[string]bool{
	"version": true, "plan": true, "create": true, "restore": true, "import-archive": true, "verify-archive": true,
	"disk-usage": true, "compare-artifacts": true, "export-files": true, "exports": true, "junit": true,
	"compare-junit": true, "compare-timings": true, "review-packet": true, "provenance": true, "reproduce": true,
	"matrix": true, "cleanup": true, "service": true, "install": true, "upgrade-check": true, "inspect": true,
	"grow": true, "compact": true, "recreate": true, "idle": true, "inspect-checkpoint": true, "compare-checkpoints": true,
	"wait": true, "verify-export": true,
}

// printJSON writes one stdout document with a top-level schema_version. A list becomes its "items" field.
func printJSON(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	head := fmt.Sprintf(`{"schema_version":%d`, jsonSchemaVersion)
	switch {
	case string(data) == "{}":
		data = []byte(head + "}")
	case data[0] == '{':
		data = append([]byte(head+","), data[1:]...)
	default:
		data = []byte(head + `,"items":` + string(data) + "}")
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return err
	}
	buf.WriteByte('\n')
	_, err = w.Write(buf.Bytes())
	return err
}

// cutJSONFlag removes --json from the options before any "--".
func cutJSONFlag(args []string) ([]string, bool) {
	rest, found := make([]string, 0, len(args)), false
	for i, arg := range args {
		if arg == "--" {
			return append(rest, args[i:]...), found
		}
		if arg == "--json" {
			found = true
			continue
		}
		rest = append(rest, arg)
	}
	return rest, found
}

var errJSONUnsupported = clierr.With(errors.New("--json is only supported by commands that report state or results"), clierr.InvalidInput)
