//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
)

// StateVersion is the instance record format this CLI writes. Every reader of a
// Spec checks it. Bump it, with a new stateMigrations step, whenever an older CLI
// could misread or drop a field: older CLIs refuse a newer version.
const StateVersion = 1

// stateMigrations[v] upgrades a decoded record from version v to v+1 in place.
// Steps must be idempotent so a rerun after an interruption is safe.
var stateMigrations = [StateVersion]func(map[string]json.RawMessage) error{
	// v0.2-beta and earlier omitted state_version; the fields are unchanged.
	func(map[string]json.RawMessage) error { return nil },
}

const stateBackupSuffix = ".premigration"

var specFieldNames = func() (names []string) {
	t := reflect.TypeFor[Spec]()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
	}
	return names
}()

func checkStateVersion(version int) error {
	if version < 0 || version > StateVersion {
		return clierr.With(fmt.Errorf("unsupported instance state_version %d (this CLI reads up to %d)", version, StateVersion), clierr.IncompatibleState)
	}
	return nil
}

// migrateFields upgrades a decoded record in place and returns its original version.
func migrateFields(fields map[string]json.RawMessage) (int, error) {
	if fields == nil {
		return 0, clierr.With(errors.New("invalid instance record"), clierr.IncompatibleState)
	}
	version := 0
	if raw, ok := fields["state_version"]; ok {
		if err := json.Unmarshal(raw, &version); err != nil {
			return 0, clierr.With(fmt.Errorf("invalid instance state_version: %w", err), clierr.IncompatibleState)
		}
	}
	if err := checkStateVersion(version); err != nil {
		return version, err
	}
	for v := version; v < StateVersion; v++ {
		if err := stateMigrations[v](fields); err != nil {
			return version, fmt.Errorf("migrate instance state to version %d: %w", v+1, err)
		}
		fields["state_version"] = json.RawMessage(strconv.Itoa(v + 1))
	}
	return version, nil
}

func decodeSpec(data []byte) (Spec, error) {
	var sp Spec
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return sp, err
	}
	if _, err := migrateFields(fields); err != nil {
		return sp, err
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return sp, err
	}
	return sp, json.Unmarshal(data, &sp)
}

// writeSpec keeps fields of the existing record that this CLI does not know,
// and refuses to replace a record written in a newer format.
func writeSpec(path string, sp Spec) error {
	var fields map[string]json.RawMessage
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
		if _, err := migrateFields(fields); err != nil {
			return err
		}
		for _, name := range specFieldNames {
			delete(fields, name)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	sp.StateVersion = StateVersion
	data, err := json.Marshal(sp)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	return writeJSON(path, fields)
}

// migrateRecord persists pending migrations of an instance record. The caller
// holds the exclusive instance lock. The original stays in a backup beside the
// record until the migrated record is written, and a rerun resumes from
// whichever complete record is present. Invalid and newer records are left
// unchanged for Read to report.
func migrateRecord(dir string) error {
	path := filepath.Join(dir, "instance.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return nil
	}
	version, err := migrateFields(fields)
	if clierr.Of(err) == clierr.IncompatibleState {
		return nil
	} else if err != nil {
		return err
	}
	backup := path + stateBackupSuffix
	if version < StateVersion {
		if err := writeAtomic(backup, data); err != nil {
			return err
		}
		if err := writeJSON(path, fields); err != nil {
			return err
		}
	}
	if err := os.Remove(backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
