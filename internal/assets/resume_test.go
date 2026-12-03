package assets

import (
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestInterruptedBaseDownloadResumesValidatedBytes(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%t", changed), func(t *testing.T) {
			const body = "the complete pinned image"
			const interrupted = 7
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch requests.Add(1) {
				case 1:
					w.Header().Set("ETag", `"initial"`)
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
					fmt.Fprint(w, body[:interrupted])
				case 2:
					if r.Header.Get("Range") != "bytes=7-" || r.Header.Get("If-Range") != `"initial"` {
						t.Errorf("wrong continuation headers: %v", r.Header)
					}
					tag := `"initial"`
					if changed {
						// A server returning 206 despite a changed validator must
						// not be allowed to append its bytes to the partial file.
						tag = `"changed"`
					}
					w.Header().Set("ETag", tag)
					w.Header().Set("Content-Length", strconv.Itoa(len(body)-interrupted))
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", interrupted, len(body)-1, len(body)))
					w.WriteHeader(http.StatusPartialContent)
					fmt.Fprint(w, body[interrupted:])
				case 3:
					if !changed || r.Header.Get("Range") != "" || r.Header.Get("If-Range") != "" {
						t.Errorf("unexpected clean retry: %v", r.Header)
					}
					w.Header().Set("ETag", `"changed"`)
					fmt.Fprint(w, body)
				default:
					t.Error("unexpected extra download")
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer server.Close()
			home := t.TempDir()
			sum := fmt.Sprintf("%x", sha512.Sum512([]byte(body)))
			if _, err := ensureBase(home, false, server.URL, sum, 128); err == nil {
				t.Fatal("incomplete image was accepted")
			}
			final := filepath.Join(home, "images", BaseFilename)
			if _, err := os.Stat(final); !os.IsNotExist(err) {
				t.Fatalf("incomplete image became available: %v", err)
			}
			if _, err := ensureBase(home, true, server.URL, sum, 128); err == nil {
				t.Fatal("incomplete image available offline")
			}
			path, err := ensureBase(home, false, server.URL, sum, 128)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != body {
				t.Fatalf("published %q: %v", data, err)
			}
			want := int32(2)
			if changed {
				want = 3
			}
			if requests.Load() != want {
				t.Fatalf("got %d downloads, want %d", requests.Load(), want)
			}
		})
	}
}
