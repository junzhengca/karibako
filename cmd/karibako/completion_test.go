//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCompletionReadsStoppedStateWithoutOpeningStore(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("KARIBAKO_HOME", home)
	dir := filepath.Join(home, "instances", "saved-box")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := `{"name":"saved-box","id":"12345678901234567890123456789012","tasks":{"smoke-check":["true"],"build":["true"]}}`
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := completionCandidates("ins", nil); !slices.Contains(got, "inspect") {
		t.Errorf("completion for inspect missing from %v", got)
	}
	for _, test := range []struct {
		words  []string
		prefix string
		want   []string
	}{
		{[]string{"inspect"}, "sav", []string{"saved-box"}},
		{[]string{"task", "saved-box", "--background"}, "smo", []string{"smoke-check"}},
		{[]string{"task", "saved-box", "--wait-port=4321", "--wait-timeout", "5s"}, "bu", []string{"build"}},
		{[]string{"task", "saved-box", "build"}, "--", nil},
		{[]string{"exec", "saved-box", "--", "true"}, "--", nil},
		{[]string{"plan"}, "--mem", []string{"--memory"}},
		{nil, "--err", []string{"--error-format"}},
		{nil, "--error-format=j", []string{"--error-format=json"}},
		{[]string{"--error-format"}, "j", []string{"json"}},
		{[]string{"--error-format", "="}, "j", []string{"json"}},
		{[]string{"--error-format", "json", "inspect"}, "sav", []string{"saved-box"}},
		{[]string{"--error-format", "=", "json", "inspect"}, "sav", []string{"saved-box"}},
		{[]string{"--error-format=json", "task", "saved-box"}, "bu", []string{"build"}},
		{[]string{"--error-format", "unknown"}, "ins", nil},
		{nil, "--lock", []string{"--lock-timeout"}},
		{[]string{"--lock-timeout"}, "3", nil},
		{[]string{"--lock-timeout", "30s", "--error-format=json", "inspect"}, "sav", []string{"saved-box"}},
		{[]string{"--error-format=json", "--lock-timeout=30s", "inspect"}, "sav", []string{"saved-box"}},
	} {
		if got := completionCandidates(test.prefix, test.words); !slices.Equal(got, test.want) {
			t.Errorf("complete %v %q = %v, want %v", test.words, test.prefix, got, test.want)
		}
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 1 || entries[0].Name() != "instances" {
		t.Fatalf("completion initialized state: %v, %v", entries, err)
	}
}
