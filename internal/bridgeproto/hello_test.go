package bridgeproto

import (
	"bytes"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
)

func sized(size int, body string) []byte {
	return append([]byte(Magic+string([]byte{byte(size >> 8), byte(size)})), body...)
}

func frame(body string) []byte { return sized(len(body), body) }

func TestReadRejectsMalformedAndOversizedFrames(t *testing.T) {
	big := `{"version":1,"capabilities":["` + strings.Repeat("x", MaxFrame) + `"]}`
	for name, tc := range map[string]struct {
		input  []byte
		legacy bool
	}{
		"ssh banner":        {input: []byte("SSH-2.0-OpenSSH_9.9\r\n"), legacy: true},
		"closed":            {legacy: true},
		"short magic":       {input: []byte("KARIBAKO")},
		"bad magic":         {input: []byte("KARIBAKO-BRIDGX\n\x00\x02{}")},
		"zero length":       {input: frame("")},
		"oversized length":  {input: frame(big)},
		"maximum length":    {input: sized(0xffff, big)},
		"truncated payload": {input: sized(20, `{"version":1}`)},
		"not json":          {input: frame("hello")},
		"wrong type":        {input: frame(`{"version":"1"}`)},
		"version zero":      {input: frame(`{"version":0,"capabilities":[]}`)},
		"missing version":   {input: frame("{}")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Read(bytes.NewReader(tc.input))
			if err == nil || errors.Is(err, ErrLegacy) != tc.legacy {
				t.Fatalf("Read(%q) = %v, legacy %v", tc.input, err, tc.legacy)
			}
		})
	}
}

func TestWriteRefusesOversizedHello(t *testing.T) {
	if err := Write(io.Discard, Hello{Version: 1, Capabilities: []string{strings.Repeat("x", MaxFrame)}}); err == nil {
		t.Fatal("wrote a hello larger than MaxFrame")
	}
}

func FuzzRead(f *testing.F) {
	var ok bytes.Buffer
	_ = Write(&ok, Hello{Version: 1, Capabilities: []string{CapSSH}})
	f.Add(ok.Bytes())
	f.Add([]byte("SSH-2.0-Go\r\n"))
	f.Add(sized(MaxFrame+1, ""))
	f.Fuzz(func(t *testing.T, input []byte) {
		h, err := Read(bytes.NewReader(input))
		if err != nil {
			return
		}
		size := int(input[len(Magic)])<<8 | int(input[len(Magic)+1])
		if !bytes.HasPrefix(input, []byte(Magic)) || size < 1 || size > MaxFrame || h.Version < 1 {
			t.Fatalf("accepted %q as %+v", input, h)
		}
	})
}

func TestOfferAndAnswerNegotiateCommonCapabilities(t *testing.T) {
	host, guest := net.Pipe()
	defer host.Close()
	go func() {
		defer guest.Close()
		_, _ = Answer(guest, []string{CapSSH, "future-guest-only"})
	}()
	got, err := Offer(host, Hello{Version: Version + 1, Capabilities: []string{CapSSH, CapServices}})
	if err != nil || got.Version != Version || !slices.Equal(got.Capabilities, []string{CapSSH}) {
		t.Fatalf("Offer = %+v, %v", got, err)
	}
}

func TestOfferRefusesCapabilitiesItDidNotOffer(t *testing.T) {
	for name, reply := range map[string]Hello{
		"capability": {Version: 1, Capabilities: []string{CapSSH, "port-forward"}},
		"version":    {Version: 2, Capabilities: []string{CapSSH}},
	} {
		t.Run(name, func(t *testing.T) {
			host, guest := net.Pipe()
			defer host.Close()
			go func() {
				defer guest.Close()
				if _, err := Read(guest); err == nil {
					_ = Write(guest, reply)
				}
			}()
			if _, err := Offer(host, Hello{Version: 1, Capabilities: []string{CapSSH}}); err == nil {
				t.Fatalf("accepted unoffered %s", name)
			}
		})
	}
}

func TestOfferReportsLegacyGuest(t *testing.T) {
	host, guest := net.Pipe()
	defer host.Close()
	go func() {
		defer guest.Close()
		go io.Copy(io.Discard, guest)
		_, _ = io.WriteString(guest, "SSH-2.0-OpenSSH_9.9\r\n")
	}()
	if _, err := Offer(host, Hello{Version: 1, Capabilities: []string{CapSSH}}); !errors.Is(err, ErrLegacy) {
		t.Fatalf("Offer against sshd = %v, want ErrLegacy", err)
	}
}
