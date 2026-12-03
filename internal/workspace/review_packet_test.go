package workspace

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewPacketOfflineAcceptsBothGitObjectWidths(t *testing.T) {
	for _, width := range []int{40, 64} {
		base, head := strings.Repeat("a", width), strings.Repeat("b", width)
		saved, err := json.Marshal(receipt{InitialHEAD: base, Head: head})
		if err != nil {
			t.Fatal(err)
		}
		patch := []byte("patch")
		generation := fmt.Sprintf("%x", sha256.Sum256(saved))
		manifest := ReviewPacketManifest{
			Version: 1, Name: "fixture", Generation: generation, Base: base, Head: head,
			Files: []ReviewPacketFile{
				{Path: packetReceiptName, Size: int64(len(saved)), SHA256: generation},
				{Path: packetPatchName, Size: int64(len(patch)), SHA256: fmt.Sprintf("%x", sha256.Sum256(patch))},
			},
		}
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		for name, data := range map[string][]byte{packetReceiptName: saved, packetPatchName: patch, packetManifestName: raw} {
			entry, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "review.zip")
		if err := os.WriteFile(path, archive.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := VerifyReviewPacket(path)
		if err != nil || got.Base != base || got.Head != head {
			t.Fatalf("width %d: got %+v, %v", width, got, err)
		}
	}
}
