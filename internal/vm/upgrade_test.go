//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpgradeCheckRequiresStopForUnavailableSupervisor(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	s := Store{Home: home}
	dir, err := s.Dir("box")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "instance.json"), Spec{Name: "box", ID: newID()}); err != nil {
		t.Fatal(err)
	}
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	report := s.CheckUpgrade()
	if report.Compatible || len(report.Instances) != 1 {
		t.Fatalf("blocked supervisor report = %+v", report)
	}
	row := report.Instances[0]
	if row.Name != "box" || !row.Running || !row.StopRequired || !strings.Contains(row.Problem, "stop this sandbox with the active CLI") {
		t.Fatalf("blocked supervisor = %+v", row)
	}
}
