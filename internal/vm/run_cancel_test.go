//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"bytes"
	"strings"
	"testing"
)

func TestLeaderWriterStripsSplitRecord(t *testing.T) {
	var out bytes.Buffer
	w := newLeaderWriter(&out)
	stream := "login noise\n" + string(w.marker) + "4242\nwarning: " + string(w.marker[:5]) + "\n"
	for i := range stream {
		if _, err := w.Write([]byte(stream[i : i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.flush(); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "login noise\nwarning: "+string(w.marker[:5])+"\n"; got != want {
		t.Fatalf("stderr = %q, want %q", got, want)
	}
	if w.pid() != 4242 {
		t.Fatalf("pid = %d", w.pid())
	}
}

func TestLeaderWriterFlushesPartialMarker(t *testing.T) {
	var out bytes.Buffer
	w := newLeaderWriter(&out)
	w.Write(w.marker[:7])
	if err := w.flush(); err != nil {
		t.Fatal(err)
	}
	if out.String() != string(w.marker[:7]) || w.pid() != 0 {
		t.Fatalf("stderr = %q pid = %d", out.String(), w.pid())
	}
	if !strings.HasPrefix(w.command(), "printf '"+string(w.marker)+"%d\\n' \"$$\" >&2; ") {
		t.Fatalf("command = %q", w.command())
	}
	var nilWriter *leaderWriter
	if nilWriter.command() != "" || nilWriter.pid() != 0 || nilWriter.flush() != nil {
		t.Fatal("nil leader writer must be inert")
	}
}

func TestKillGuestGroupWarnsWhenGuestUnreachable(t *testing.T) {
	var out bytes.Buffer
	s := Store{Home: t.TempDir()}
	sp := Spec{Name: "demo", ID: "inst"}
	s.killGuestGroup(sp, 4242, &out)
	if got := out.String(); !strings.HasPrefix(got, "Warning: could not kill guest process group 4242 in demo: ") || !strings.HasSuffix(got, "may still be running.\n") {
		t.Fatalf("stderr = %q", got)
	}
	out.Reset()
	s.killGuestGroup(sp, 1, &out)
	if out.Len() != 0 {
		t.Fatalf("no group to kill, stderr = %q", out.String())
	}
}
