package vm

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRequestBudgetPersistsWithinWindowAndScopesByInstance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "first.json")
	first := serviceRequestBudgets{path: path}
	second := serviceRequestBudgets{path: filepath.Join(dir, "second.json")}
	boot := time.Date(2030, 1, 1, 0, 0, 1, 0, time.UTC)
	const window = 10 * time.Second
	check := func(b *serviceRequestBudgets, service string, at time.Time, want time.Duration) {
		t.Helper()
		retry, err := b.take(service, 1, window, at)
		if err != nil || retry != want {
			t.Fatalf("admit %q at %s = %s, %v; want retry %s", service, at, retry, err, want)
		}
	}
	check(&first, "cache", boot, 0)
	restarted := serviceRequestBudgets{path: path}
	check(&restarted, "cache", boot.Add(time.Second), 8*time.Second)
	check(&second, "cache", boot.Add(time.Second), 0)
	check(&restarted, "other", boot.Add(time.Second), 0)
	check(&restarted, "cache", boot.Add(9*time.Second), 0)
}
