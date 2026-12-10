package project

import (
	"strings"
	"testing"
)

func TestValidateManifestRejectsNegativeLimits(t *testing.T) {
	diags := ValidateManifest([]byte("[limits]\nentries = -1\n"))
	if len(diags) != 1 || diags[0].Key != "limits" || !strings.Contains(diags[0].Message, "positive") {
		t.Fatalf("diagnostics: %v", diags)
	}
	if diags := ValidateManifest([]byte("[limits]\ntransfer_mib = 1024\n")); len(diags) != 0 {
		t.Fatalf("valid limits: %v", diags)
	}
}
