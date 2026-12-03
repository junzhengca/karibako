//go:build ignore

package main

import (
	"fmt"
	"go/build"
	"go/build/constraint"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
)

const vmIOS = "internal/vm/ios.go"
const iosWorkflow = ".github/workflows/ios.yml"
const hvfSelectionGate = "    needs: ios-selection\n" +
	"    if: ${{ !cancelled() && (needs.ios-selection.result != 'success' || needs.ios-selection.outputs.hvf != 'false') }}\n"

func hvfJob(source string) string {
	// The final job owns the simulator runner and commands. Ignore only its routing guard.
	_, job, _ := strings.Cut(source, "\n  ios-hvf:\n")
	return strings.TrimPrefix(job, hvfSelectionGate)
}

func needsHVF(paths []string, sources func(string) (string, string)) bool {
	vmChanged := false
	for _, path := range paths {
		switch {
		case path == vmIOS:
			vmChanged = true
		case path == iosWorkflow:
			before, after := sources(path)
			oldJob, newJob := hvfJob(before), hvfJob(after)
			if oldJob == "" || oldJob != newJob {
				return true
			}
		case path == "scripts/test-ios.py", strings.HasPrefix(path, "scripts/ios-test/"):
			return true
		case strings.HasPrefix(path, "internal/ios/"):
			if path != "internal/ios/worker_other.go" && !strings.HasSuffix(path, "_test.go") {
				return true
			}
		}
	}
	if !vmChanged {
		return false
	}

	before, after := sources(vmIOS)
	oldTag, oldBody, _ := strings.Cut(before, "\n")
	newTag, newBody, _ := strings.Cut(after, "\n")
	if oldBody != newBody || !constraint.IsGoBuild(oldTag) || !constraint.IsGoBuild(newTag) {
		return true
	}
	for _, arch := range []string{"amd64", "arm64"} {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "darwin", arch, false
		ctx.OpenFile = func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(before)), nil
		}
		oldMatch, oldErr := ctx.MatchFile(".", "ios.go")
		ctx.OpenFile = func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(after)), nil
		}
		newMatch, newErr := ctx.MatchFile(".", "ios.go")
		if oldErr != nil || newErr != nil || oldMatch != newMatch {
			return true
		}
	}
	return false
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run scripts/ios-checks.go BASE_COMMIT")
	}
	base := os.Args[1]
	paths, err := exec.Command("git", "diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--").Output()
	if err != nil {
		log.Printf("unable to compare PR changes, selecting iOS Simulator HVF: %v", err)
		fmt.Println("hvf=true")
		return
	}
	selected := needsHVF(strings.Split(string(paths), "\x00"), func(path string) (string, string) {
		before, oldErr := exec.Command("git", "show", base+":"+path).Output()
		after, newErr := exec.Command("git", "show", "HEAD:"+path).Output()
		if oldErr != nil || newErr != nil {
			log.Printf("unable to read both versions of %s, selecting iOS Simulator HVF", path)
			return "", ""
		}
		return string(before), string(after)
	})
	fmt.Printf("hvf=%t\n", selected)
}
