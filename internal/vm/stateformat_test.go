//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
)

// v0.2-beta-instance.json was written by `karibako create` from the v0.2-beta
// release, with only host paths and the name replaced.
func legacyStore(t *testing.T) (Store, string, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "v0.2-beta-instance.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := Store{Home: t.TempDir()}
	for _, sub := range []string{"locks", "instances/legacy-box"} {
		if err := os.MkdirAll(filepath.Join(s.Home, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(s.Home, "instances", "legacy-box", "instance.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return s, path, data
}

func lockAndRelease(t *testing.T, s Store) {
	t.Helper()
	lock, err := s.Lock("legacy-box")
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

func decodeFields(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// assertMigrated checks that the record holds the original fields plus the current version, and no backup remains.
func assertMigrated(t *testing.T, path string, original []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := decodeFields(t, original)
	want["state_version"] = float64(StateVersion)
	if got := decodeFields(t, data); !reflect.DeepEqual(got, want) {
		t.Fatalf("migrated record\n got %v\nwant %v", got, want)
	}
	if _, err := os.Stat(path + stateBackupSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup remains: %v", err)
	}
}

func TestV02BetaInstanceRecordMigrates(t *testing.T) {
	s, path, original := legacyStore(t)
	sp, err := s.Read("legacy-box")
	if err != nil || sp.StateVersion != StateVersion || sp.DiskGiB != 20 || len(sp.Tasks) != 2 || sp.Labels["ticket"] != "legacy" {
		t.Fatalf("read legacy record: %+v, %v", sp, err)
	}
	if data, _ := os.ReadFile(path); string(data) != string(original) {
		t.Fatal("read-only access changed the record")
	}
	lockAndRelease(t, s)
	assertMigrated(t, path, original)
	lockAndRelease(t, s)
	assertMigrated(t, path, original)
}

func TestStateMigrationResumesAfterInterruption(t *testing.T) {
	for name, interrupt := range map[string]func(t *testing.T, s Store, path string, original []byte){
		"failed step": func(t *testing.T, s Store, path string, original []byte) {
			step := stateMigrations[0]
			defer func() { stateMigrations[0] = step }()
			stateMigrations[0] = func(map[string]json.RawMessage) error { return errors.New("interrupted") }
			if lock, err := s.Lock("legacy-box"); err == nil {
				lock.Close()
				t.Fatal("failed migration step was ignored")
			}
			if data, _ := os.ReadFile(path); string(data) != string(original) {
				t.Fatal("failed migration changed the record")
			}
		},
		"after backup": func(t *testing.T, s Store, path string, original []byte) {
			if err := os.WriteFile(path+stateBackupSuffix, original, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".state-123"), original[:10], 0600); err != nil {
				t.Fatal(err)
			}
		},
		"before backup removal": func(t *testing.T, s Store, path string, original []byte) {
			if err := migrateRecord(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path+stateBackupSuffix, original, 0600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, path, original := legacyStore(t)
			interrupt(t, s, path, original)
			lockAndRelease(t, s)
			assertMigrated(t, path, original)
		})
	}
}

func TestWriteSpecKeepsUnknownFieldsAndRefusesNewerRecords(t *testing.T) {
	s, path, _ := legacyStore(t)
	var record map[string]any
	if err := json.Unmarshal(must(os.ReadFile(path)), &record); err != nil {
		t.Fatal(err)
	}
	record["state_version"] = StateVersion
	record["future_field"] = map[string]any{"kept": true}
	record["forwards"] = map[string]any{"web": 8080}
	if err := os.WriteFile(path, must(json.Marshal(record)), 0600); err != nil {
		t.Fatal(err)
	}
	sp, err := s.Read("legacy-box")
	if err != nil {
		t.Fatal(err)
	}
	sp.DiskGiB, sp.Forwards = 30, nil
	if err := writeSpec(path, sp); err != nil {
		t.Fatal(err)
	}
	got := decodeFields(t, must(os.ReadFile(path)))
	if !reflect.DeepEqual(got["future_field"], map[string]any{"kept": true}) || got["disk_gib"] != float64(30) || got["forwards"] != nil {
		t.Fatalf("rewritten record: %v", got)
	}

	newer := []byte(`{"name":"legacy-box","id":"884bd24310b19efd89b694d13b326030","state_version":2,"future_field":1}`)
	if err := os.WriteFile(path, newer, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeSpec(path, sp); clierr.Of(err) != clierr.IncompatibleState {
		t.Fatalf("rewrote newer record: %v", err)
	}
	lockAndRelease(t, s)
	if _, err := s.Read("legacy-box"); clierr.Of(err) != clierr.IncompatibleState {
		t.Fatalf("read newer record: %v", err)
	}
	if string(must(os.ReadFile(path))) != string(newer) {
		t.Fatal("newer record was modified")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
