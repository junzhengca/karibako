package project

import (
	"bytes"
	"testing"
)

func TestGrantEditPreservesUnrelatedInlineGrant(t *testing.T) {
	src := []byte(`# Before both grants
grants = [
  { repo="/fixture", name="first", kind="http", port=8123, endpoint="http://localhost:18120", methods=["GET"] },
  # Keep this comment and the next grant's formatting.
  { repo="/other", name="second", kind="http", port=8123, endpoint="http://localhost:18120", methods=["GET"] },
]
# After both grants
`)
	value := grant{Service: Service{Name: "first", Kind: "http", Port: 8123, Methods: []string{"GET"}},
		Repo: "/fixture", HostEndpoint: "http://localhost:18121"}
	changed, err := updateGrantConfig(src, 0, value)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(changed, src[bytes.Index(src, []byte("  # Keep")):]) {
		t.Fatalf("unrelated grant changed:\n%s", changed)
	}
	var decoded hostGrants
	if err := decodeManifest("config.toml", changed, "", &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Grants) != 2 || !equalGrant(decoded.Grants[0], value) {
		t.Fatalf("replacement did not round trip: %+v", decoded.Grants)
	}
	value.Name = "third"
	changed, err = updateGrantConfig(changed, -1, value)
	if err != nil {
		t.Fatal(err)
	}
	if err := decodeManifest("config.toml", changed, "", &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Grants) != 3 || !equalGrant(decoded.Grants[2], value) {
		t.Fatalf("new grant did not append: %+v", decoded.Grants)
	}
}
