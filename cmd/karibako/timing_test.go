//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareTimingsChecksResourcesBeforeComputingMedian(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KARIBAKO_HOME", filepath.Join(root, "state"))
	receipt := func(id, memory, elapsed int) string {
		path := filepath.Join(root, fmt.Sprintf("receipt-%d.json", id))
		data := fmt.Sprintf(`{"version":1,"run_id":"%032x","task":"test","profile_sha256":"%s",
"resources":{"host":"linux-amd64","guest":"linux/amd64","accelerator":"kvm","firmware":"bios","vcpus":1,"memory_mib":%d,"disk_gib":3},
"elapsed_ms":%d,"exit_status":0}`, id, strings.Repeat("a", 64), memory, elapsed)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	leftA, leftB := receipt(1, 512, 10), receipt(2, 512, 20)
	rightA, rightB := receipt(3, 512, 30), receipt(4, 512, 70)
	mismatch := receipt(5, 768, 70)
	for _, after := range []string{rightB, mismatch} {
		var out bytes.Buffer
		err := cli(context.Background(), []string{"compare-timings", "--before", leftA, "--before", leftB, "--after", rightA, "--after", after}, nil, &out, io.Discard)
		var report struct {
			Comparable bool
			Before     struct {
				Samples  int
				MedianMS *float64 `json:"median_ms"`
			}
			After struct {
				Samples  int
				MedianMS *float64 `json:"median_ms"`
			}
			Mismatches []json.RawMessage
		}
		if decodeErr := json.Unmarshal(out.Bytes(), &report); decodeErr != nil {
			t.Fatalf("decode comparison: %v\n%s", decodeErr, out.String())
		}
		if report.Before.Samples != 2 || report.After.Samples != 2 {
			t.Fatalf("wrong sample counts: %s", out.String())
		}
		if after == mismatch {
			if err == nil || report.Comparable || len(report.Mismatches) == 0 || report.Before.MedianMS != nil || report.After.MedianMS != nil {
				t.Fatalf("compared unlike resources: %v and %s", err, out.String())
			}
		} else if err != nil || !report.Comparable || report.Before.MedianMS == nil || report.After.MedianMS == nil || *report.Before.MedianMS != 15 || *report.After.MedianMS != 50 {
			t.Fatalf("wrong matched medians: %v and %s", err, out.String())
		}
	}
}
