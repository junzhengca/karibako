package assets

import (
	"crypto/sha256"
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

func TestOpenLocalImageChecksDigestAndPathSafety(t *testing.T) {
	home := t.TempDir()
	images := filepath.Join(home, "images")
	if err := os.Mkdir(images, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("fake windows qcow2 payload")
	sum := fmt.Sprintf("%x", sha256.Sum256(payload))
	imgPath := filepath.Join(images, "win11-eval.qcow2")
	if err := os.WriteFile(imgPath, payload, 0600); err != nil {
		t.Fatal(err)
	}

	got, err := OpenLocalImage(home, "win11-eval.qcow2", strings.ToUpper(sum))
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	if got.Name() != imgPath {
		t.Fatalf("OpenLocalImage = %q, %v; want %q", got.Name(), err, imgPath)
	}
	if _, err := OpenLocalImage(home, "win11-eval.qcow2", strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch, got %v", err)
	}
	if _, err := OpenLocalImage(home, "missing.qcow2", sum); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing image error, got %v", err)
	}
	for _, bad := range []string{"../win11-eval.qcow2", `sub\win.qcow2`, "sub/win.qcow2", "win.iso", ""} {
		if _, err := OpenLocalImage(home, bad, sum); err == nil {
			t.Fatalf("accepted unsafe filename %q", bad)
		}
	}
}

func TestCustomLinuxImageCachesVerifiedLocalBytesByDigest(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "images")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "custom.qcow2")
	original := []byte("original image bytes")
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(original))
	image := CustomLinuxImage("custom.qcow2", "", sum)
	cached, err := image.Ensure(home, true)
	if err != nil || cached == source || filepath.Base(cached) != "linux-"+sum+".qcow2" {
		t.Fatalf("cache = %q, %v", cached, err)
	}
	if err := os.WriteFile(source, []byte("different image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := image.Ensure(home, true); err != nil {
		t.Fatalf("original cache depends on the source: %v", err)
	}
	bytes, err := os.ReadFile(cached)
	if err != nil || string(bytes) != string(original) {
		t.Fatalf("cached image = %q, %v", bytes, err)
	}
	if err := os.Remove(cached); err != nil {
		t.Fatal(err)
	}
	if _, err := image.Ensure(home, true); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("changed source: %v", err)
	}
	if _, err := os.Stat(cached); !os.IsNotExist(err) {
		t.Fatalf("unverified image was published: %v", err)
	}
}
