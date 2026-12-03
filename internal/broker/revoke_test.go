package broker

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRevocationRejectsRequestAfterEarlierServicePreamble(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
	}))
	defer upstream.Close()
	grant := Grant{Name: "cache", Kind: "http", Endpoint: upstream.URL, Methods: []string{"GET"}}

	var revoked atomic.Bool
	preamble := make(chan struct{}, 1)
	host, guest := net.Pipe()
	defer guest.Close()
	guest.SetDeadline(time.Now().Add(5 * time.Second))
	go ServeWithLookup(host, func(name string) (Grant, bool) {
		allowed := name == grant.Name && !revoked.Load()
		if allowed {
			preamble <- struct{}{}
		}
		return grant, allowed
	})
	if _, err := io.WriteString(guest, "cache\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-preamble:
	case <-time.After(5 * time.Second):
		t.Fatal("broker did not resolve the preamble")
	}
	revoked.Store(true)
	if _, err := io.WriteString(guest, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(guest), &http.Request{Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || hits.Load() != 0 {
		t.Fatalf("revoked request returned %d with %d upstream calls", resp.StatusCode, hits.Load())
	}
}
