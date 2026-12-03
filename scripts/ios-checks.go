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

func needsHVF(paths []string, vmSource func() (string, string)) bool {
	vmChanged := false
	for _, path := range paths {
		switch {
		case path == vmIOS:
			vmChanged = true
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

	before, after := vmSource()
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
	selected := needsHVF(strings.Split(string(paths), "\x00"), func() (string, string) {
		before, oldErr := exec.Command("git", "show", base+":"+vmIOS).Output()
		after, newErr := exec.Command("git", "show", "HEAD:"+vmIOS).Output()
		if oldErr != nil || newErr != nil {
			log.Print("unable to read both versions of the VM iOS source, selecting iOS Simulator HVF")
			return "", ""
		}
		return string(before), string(after)
	})
	fmt.Printf("hvf=%t\n", selected)
}
