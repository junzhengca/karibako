//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestJUnitValidatesSelectedGeneration(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	var out bytes.Buffer
	err := cli(context.Background(), []string{"junit", "example", "invalid", "test.xml"}, nil, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "expected a 64-character lowercase export generation") || out.Len() != 0 {
		t.Fatalf("expected generation validation with no partial summary, got %v and %q", err, &out)
	}
}

func TestJUnitCountsTestcasesRatherThanSuiteTotals(t *testing.T) {
	doc := `<?xml version="1.0"?>
<testsuites tests="200" failures="199">
  <testsuite name="outer"><testsuite name="inner">
    <testcase classname="C" name="pass" />
    <testcase name="skip"><skipped /></testcase>
    <testcase name="fail"><failure /><skipped /></testcase>
    <testcase name="error"><error /></testcase>
  </testsuite></testsuite>
</testsuites>`
	cases, err := parseJUnitCases([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []junitCase{{"C", "pass", "passed"}, {"inner", "skip", "skipped"}, {"inner", "fail", "failed"}, {"inner", "error", "failed"}}
	if !reflect.DeepEqual(cases, want) {
		t.Fatalf("got %+v, want %+v", cases, want)
	}
}

func TestJUnitRejectsDirectivesAndExtraRoots(t *testing.T) {
	for _, report := range []string{
		`<!DOCTYPE testsuite SYSTEM "http://example.invalid/report.dtd"><testsuite/>`,
		`<testsuite/><testsuite/>`,
		`<testsuite><testcase name="broken"></testsuite>`,
	} {
		if _, err := parseJUnitCases([]byte(report)); err == nil {
			t.Errorf("accepted %s", report)
		}
	}
}
