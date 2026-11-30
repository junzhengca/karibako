package assets

import (
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConcurrentDownloadPublishesOneVerifiedImage(t *testing.T) {
	const body = "test base disk"
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	home := t.TempDir()
	sum := fmt.Sprintf("%x", sha512.Sum512([]byte(body)))
	results := make(chan error, 6)
	for range cap(results) {
		go func() {
			path, err := ensureBase(home, false, server.URL, sum, 100)
			if err == nil && path != filepath.Join(home, "images", BaseFilename) {
				err = fmt.Errorf("unexpected cache path %q", path)
			}
			results <- err
		}()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("downloaded %d times", hits.Load())
	}
	path, err := ensureBase(home, true, server.URL, sum, 100)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != body {
		t.Fatalf("cached %q: %v", b, err)
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureBase(home, true, server.URL, sum, 100); err == nil || !strings.Contains(err.Error(), "SHA-512") {
		t.Fatalf("corrupt offline cache: %v", err)
	}
	if _, err := ensureBase(home, false, server.URL, sum, 100); err != nil || hits.Load() != 2 {
		t.Fatalf("repair: %v, %d downloads", err, hits.Load())
	}
}

func TestOfflineMissDescribesWhereToPutImage(t *testing.T) {
	home := t.TempDir()
	_, err := EnsureBase(home, true)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, "images", BaseFilename)) {
		t.Fatalf("missing offline image: %v", err)
	}
}

func TestFailedDownloadsLeaveNoImage(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		code, limit int
		want        string
	}{
		{"bad status", "missing", 404, 100, "404"},
		{"wrong digest", "bad", 200, 100, "SHA-512"},
		{"size limit", "too big", 200, 3, "exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				w.(http.Flusher).Flush()
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			home := t.TempDir()
			_, err := ensureBase(home, false, server.URL, strings.Repeat("0", 128), int64(tc.limit))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q in error; got %v", tc.want, err)
			}
			entries, err := os.ReadDir(filepath.Join(home, "images"))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if !strings.HasSuffix(entry.Name(), ".lock") {
					t.Errorf("left %s", entry.Name())
				}
			}
		})
	}
}
