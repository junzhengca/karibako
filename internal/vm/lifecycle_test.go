//go:build (windows || linux) && amd64

package vm

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestVMStartsWithoutNICAndWithPrivateControl(t *testing.T) {
	args := machineArgs(Spec{CPUs: 2, MemoryMiB: 1024}, "127.0.0.1:32123")
	for _, want := range []string{Accelerator, "none", "-nodefaults", "-no-user-config", "virtserialport,chardev=control,name=org.karibako.control"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %q", want)
		}
	}
	var offline bool
	for i, a := range args {
		if a == "-nic" && args[i+1] == "none" {
			offline = true
		}
		if a == "-netdev" {
			t.Fatal("unexpected network device")
		}
	}
	if !offline {
		t.Fatal("offline setting missing")
	}
}
func TestControlRequiresSecretBeforeShutdown(t *testing.T) {
	calls := 0
	h := controlHandler("secret", "instance-id", func(bool) { calls++ })
	for _, token := range []string{"", "wrong", "secret"} {
		req := httptest.NewRequest(http.MethodPost, "/stop", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if token != "secret" && out.Code != http.StatusForbidden {
			t.Fatal(out.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("stopped %d times", calls)
	}
}
