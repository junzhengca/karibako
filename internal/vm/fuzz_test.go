//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/project"
)

// Fixed identities keep saved corpus entries reproducible.
var fuzzSpec = Spec{Name: "box", ID: strings.Repeat("a", 32)}

func fuzzDir(f *testing.F, s Store, sub ...string) string {
	dir, err := s.Dir(fuzzSpec.Name)
	if err != nil {
		f.Fatal(err)
	}
	dir = filepath.Join(append([]string{dir}, sub...)...)
	if err := os.MkdirAll(dir, 0700); err != nil {
		f.Fatal(err)
	}
	return dir
}

func fuzzWrite(t *testing.T, path string, data []byte) {
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func FuzzBackgroundTaskStatus(f *testing.F) {
	s := Store{Home: f.TempDir()}
	id := strings.Repeat("b", 32)
	dir := fuzzDir(f, s, "runs", id)
	code := 3
	for _, status := range []taskStatus{
		{Version: firstTaskFormatVersion, State: "completed", ExitCode: &code},
		{Version: cancellableTaskVersion, State: "cancelled", CancelError: "guest exited"},
		{Version: taskFormatVersion, Task: "build", State: "running", StdoutTruncated: true},
		{Version: taskFormatVersion, Task: "build", State: "failed", Error: "lost connection"},
		{Version: firstTaskFormatVersion, State: "cancelled"},
	} {
		status.ID = id
		if err := writeTaskRecord(dir, taskRecord{taskStatus: status, InstanceID: fuzzSpec.ID, Argv: []string{"make", "test"}}); err != nil {
			f.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "status.json"))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzWrite(t, filepath.Join(dir, "status.json"), data)
		result, err := s.BackgroundTaskResult(fuzzSpec, id)
		if err != nil {
			return
		}
		if result.ID != id || !slices.Contains([]string{"running", "completed", "failed", "cancelled", "interrupted"}, result.State) ||
			result.Version < firstTaskFormatVersion || result.Version > taskFormatVersion {
			t.Fatalf("accepted invalid task status %+v", result.taskStatus)
		}
	})
}

func FuzzPackReceipt(f *testing.F) {
	s := Store{Home: f.TempDir()}
	dir := fuzzDir(f, s)
	receiptPath, setupPath := filepath.Join(dir, packReceiptFilename), filepath.Join(dir, "setup.json")
	selections := []project.PackSelection{
		{Recipe: project.PackPin{Name: "jdk", Version: "21", SHA256: strings.Repeat("c", 64)}, FirstSetup: 1, SetupCommands: 2},
		{Recipe: project.PackPin{Name: "node", Version: "22", SHA256: strings.Repeat("d", 64)}},
	}
	if err := initPackReceipt(dir, fuzzSpec, selections); err != nil {
		f.Fatal(err)
	}
	receipt, err := os.ReadFile(receiptPath)
	if err != nil {
		f.Fatal(err)
	}
	code := 1
	for _, progress := range []setupProgress{
		{Version: receiptSetupVersion, Hooks: [][]string{{"a"}, {"b"}, {"c"}}, Completed: 1, LastExitCode: &code},
		{Version: receiptSetupVersion, Hooks: [][]string{{"a"}, {"b"}}, Completed: 2, Skipped: []int{1}},
		{Version: receiptSetupVersion, Hooks: [][]string{{"a"}, {"b"}}, Completed: 0, Uncertain: true},
	} {
		progress.InstanceID = fuzzSpec.ID
		if err := writeJSON(setupPath, progress); err != nil {
			f.Fatal(err)
		}
		setup, err := os.ReadFile(setupPath)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(receipt, setup)
	}
	f.Add(receipt, []byte(nil))
	f.Fuzz(func(t *testing.T, receipt, setup []byte) {
		fuzzWrite(t, receiptPath, receipt)
		if len(setup) == 0 {
			os.Remove(setupPath)
		} else {
			fuzzWrite(t, setupPath, setup)
		}
		got, err := s.ReadPackReceipt(fuzzSpec)
		if err != nil {
			return
		}
		for _, pack := range got.Packs {
			p := pack.Setup
			if p == nil || p.Completed < 0 || p.Skipped < 0 || p.Completed+p.Skipped > max(pack.SetupCommands, 0) ||
				!slices.Contains([]string{"pending", "not_required", "completed", "completed_with_skips", "uncertain", "failed"}, p.State) {
				t.Fatalf("accepted invalid pack setup %+v for %+v", p, pack.PackSelection)
			}
		}
	})
}
