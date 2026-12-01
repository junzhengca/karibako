//go:build (windows || linux) && amd64

package vm

import (
	"strings"
	"testing"
)

func TestInstanceNamesStayInStore(t *testing.T) {
	for _, bad := range []string{"", "..", "../work", "C:", "con", "com1", "a.b", "A", "a b", strings.Repeat("a", 33)} {
		if ValidName(bad) {
			t.Errorf("unsafe instance name %q", bad)
		}
	}
	if !ValidName("fix-parser2") {
		t.Fatal("rejected ordinary name")
	}
}
func TestCommandPreservesLiteralArguments(t *testing.T) {
	got, err := command([]string{"echo", "two words", "it's literal", "", "$HOME"})
	if err != nil {
		t.Fatal(err)
	}
	want := "cd /workspace && exec 'echo' 'two words' 'it'\\''s literal' '' '$HOME'"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := command([]string{"bad\x00value"}); err == nil {
		t.Fatal("accepted NUL")
	}
}
func TestLockReleasedAndRejectsConcurrentMutation(t *testing.T) {
	name := t.TempDir() + "/busy"
	first, err := acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := acquire(name); err == nil {
		second.Close()
		t.Fatal("double acquisition")
	}
	first.Close()
	third, err := acquire(name)
	if err != nil {
		t.Fatal(err)
	}
	third.Close()
}
