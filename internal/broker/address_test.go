package broker

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeDNS answers every query for any name with the current address, like a
// rebinding or misconfigured DNS server.
func fakeDNS(t *testing.T, current *atomic.Pointer[netip.Addr]) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			q, end := buf[:n], 12
			for end < n && q[end] != 0 {
				end += int(q[end]) + 1
			}
			if end += 5; end > n {
				continue
			}
			qtype, addr := binary.BigEndian.Uint16(q[end-4:]), *current.Load()
			resp := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, q[12:end]...)
			if (qtype == 1 && addr.Is4()) || (qtype == 28 && addr.Is6()) {
				ip := addr.AsSlice()
				resp[7] = 1
				resp = append(resp, 0xc0, 0x0c, q[end-4], q[end-3], 0, 1, 0, 0, 0, 1, 0, byte(len(ip)))
				resp = append(resp, ip...)
			}
			_, _ = pc.WriteTo(resp, from)
		}
	}()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
	}}
}

func TestValidateRejectsLiteralLinkLocalAndMetadataAddresses(t *testing.T) {
	for _, endpoint := range []string{"http://169.254.169.254/latest/", "http://169.254.0.1:8080/", "http://[fd00:ec2::254]/", "http://[fe80::1]/", "http://0.0.0.0:8080/", "http://[::]/", "http://[::ffff:169.254.169.254]/"} {
		g := Grant{Name: "meta", Kind: "http", Endpoint: endpoint, Methods: []string{"GET"}}
		if err := g.Validate(); !errors.Is(err, errBlockedAddress) {
			t.Errorf("%s: got %v", endpoint, err)
		}
		g.AllowLinkLocal = true
		if err := g.Validate(); err != nil {
			t.Errorf("%s with opt-in: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{"http://127.0.0.1:8080/", "https://10.0.0.1/", "http://[::1]/", "https://cache.example/"} {
		if err := (Grant{Name: "ok", Kind: "http", Endpoint: endpoint, Methods: []string{"GET"}}).Validate(); err != nil {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
}

func TestHostnameRebindingToMetadataIsRefusedAtDial(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer upstream.Close()
	var current atomic.Pointer[netip.Addr]
	loopback, metadata := netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("169.254.169.254")
	current.Store(&loopback)
	dialer.Resolver = fakeDNS(t, &current)
	t.Cleanup(func() { dialer.Resolver = nil })
	grant := Grant{Name: "api", Kind: "http", Endpoint: strings.Replace(upstream.URL, "127.0.0.1", "api.test", 1) + "/", Methods: []string{"GET"}}
	if err := grant.Validate(); err != nil {
		t.Fatal(err)
	}
	if resp, body := exchange(t, grant, "api", "GET", "/", "", ""); resp.StatusCode != 200 || body != "ok" {
		t.Fatalf("hostname resolving to loopback was not served: %d %q", resp.StatusCode, body)
	}
	current.Store(&metadata)
	if resp, _ := exchange(t, grant, "api", "GET", "/", "", ""); resp.StatusCode != 502 {
		t.Fatalf("hostname rebound to a metadata address got %d", resp.StatusCode)
	}
	if _, err := dialer.DialContext(t.Context(), "tcp", "api.test:80"); !errors.Is(err, errBlockedAddress) {
		t.Fatalf("dial to a hostname resolving to a metadata address: %v", err)
	}
}
