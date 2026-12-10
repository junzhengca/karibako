//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"slices"
	"strings"
	"testing"
)

func TestAndroidHostEnvDropsHostSecrets(t *testing.T) {
	t.Setenv("KARIBAKO_TEST_HOST_SECRET", "sentinel")
	t.Setenv("GITHUB_TOKEN", "sentinel")
	t.Setenv("ANDROID_EMULATOR_USE_SYSTEM_LIBS", "1")
	t.Setenv("LC_ALL", "C.UTF-8")
	env := androidHostEnv()
	for _, kv := range env {
		if strings.Contains(kv, "sentinel") || strings.HasPrefix(kv, "ANDROID_") {
			t.Fatalf("emulator environment kept %q", kv)
		}
	}
	if !slices.Contains(env, "LC_ALL=C.UTF-8") {
		t.Fatalf("emulator environment lost the locale: %q", env)
	}
}
