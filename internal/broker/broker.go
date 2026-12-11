// Package broker serves one HTTP request per explicitly granted guest stream.
package broker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type Grant struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Endpoint string   `json:"endpoint"`
	Methods  []string `json:"methods,omitempty"`
	// AllowLinkLocal is the host's opt-in to link-local, metadata and unspecified addresses.
	AllowLinkLocal bool                          `json:"allow_link_local,omitempty"`
	ExpiresAt      time.Time                     `json:"expires_at,omitzero"`
	OpenDevice     func() (net.Conn, error)      `json:"-"`
	Admit          func() (time.Duration, error) `json:"-"`
}

const (
	headerLimit    = 16 << 10
	requestLimit   = 1 << 20
	responseLimit  = 16 << 20
	streamLifetime = 30 * time.Second
)

var serviceID = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
var cachePath = regexp.MustCompile("^/(ac|cas)/[0-9a-f]{64}$")
var slots = make(chan struct{}, 8)
var linkLocalTransport = &http.Transport{
	DialContext:            (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	TLSHandshakeTimeout:    5 * time.Second,
	ResponseHeaderTimeout:  10 * time.Second,
	MaxResponseHeaderBytes: headerLimit,
	DisableKeepAlives:      true,
	DisableCompression:     true,
}
var dialer = &net.Dialer{Timeout: 5 * time.Second, Control: refuseBlocked}
var transport = func() *http.Transport {
	t := linkLocalTransport.Clone()
	t.DialContext = dialer.DialContext
	return t
}()

var errBlockedAddress = errors.New("service endpoint is a link-local, metadata or unspecified address; set allow_link_local in the host grant to permit it")
var awsMetadataV6 = netip.MustParseAddr("fd00:ec2::254")

// Link-local includes the 169.254.0.0/16 cloud metadata range and fe80::/10.
func blockedAddress(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() || a == awsMetadataV6
}

// The transport resolves the host again for every connection, so check the
// address actually dialed; a rebinding DNS answer cannot bypass Validate.
func refuseBlocked(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || blockedAddress(ap.Addr()) {
		return errBlockedAddress
	}
	return nil
}

func (g Grant) Validate() error {
	if !serviceID.MatchString(g.Name) {
		return errors.New("invalid service name")
	}
	switch g.Kind {
	case "bazel-http", "http", "go-proxy", "pypi-cache":
	default:
		return errors.New("unknown service kind")
	}
	if len(g.Endpoint) > 4096 {
		return errors.New("service URL is too long")
	}
	u, err := url.Parse(g.Endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.ContainsAny(g.Endpoint, "?#\\") || u.RawPath != "" {
		return errors.New("service requires a fixed HTTP(S) endpoint without credentials, query or fragment")
	}
	if a, err := netip.ParseAddr(u.Hostname()); err == nil && blockedAddress(a) && !g.AllowLinkLocal {
		return errBlockedAddress
	}
	p := strings.TrimSuffix(u.Path, "/")
	if p != "" && path.Clean(p) != p {
		return errors.New("service endpoint must have a canonical path")
	}
	for _, m := range g.Methods {
		if m != "GET" && m != "HEAD" && !(g.Kind == "http" && m == "POST") {
			return fmt.Errorf("invalid %s grant method %q", g.Kind, m)
		}
	}
	return nil
}

func (g Grant) target(req *http.Request) (string, bool) {
	methods := g.Methods
	if len(methods) == 0 {
		methods = []string{"GET", "HEAD"}
	}
	if !slices.Contains(methods, req.Method) {
		return "", false
	}
	if g.Kind == "http" {
		return g.Endpoint, req.RequestURI == "/"
	}
	if g.Kind == "bazel-http" {
		if !cachePath.MatchString(req.RequestURI) {
			return "", false
		}
		return strings.TrimRight(g.Endpoint, "/") + req.RequestURI, true
	}
	resource, ok := registryPath(g.Kind, req)
	if !ok {
		return "", false
	}
	return strings.TrimRight(g.Endpoint, "/") + resource, true
}

func streamDevice(stream io.ReadWriteCloser, input io.Reader, open func() (net.Conn, error), expiry time.Time, observation *Observation) error {
	if conn, ok := stream.(net.Conn); ok {
		if err := conn.SetDeadline(expiry); err != nil {
			return err
		}
	}
	device, err := open()
	if err != nil {
		return err
	}
	defer device.Close()
	done := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(device, input)
		_ = device.Close()
		done <- n
	}()
	observation.ResponseBytes, err = io.Copy(stream, device)
	_ = stream.Close()
	_ = device.Close()
	observation.RequestBytes = <-done
	return err
}

func reject(conn io.Writer, status int, why error) error {
	_, err := fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", status, http.StatusText(status))
	return errors.Join(why, err)
}

// Apply a host-owned allowance only after the request is otherwise admitted.
func admitRequest(conn io.Writer, g Grant) error {
	if g.Admit == nil {
		return nil
	}
	retry, err := g.Admit()
	if err != nil {
		return reject(conn, http.StatusServiceUnavailable, err)
	}
	if retry <= 0 {
		return nil
	}
	seconds := retry / time.Second
	if retry%time.Second != 0 {
		seconds++
	}
	_, err = fmt.Fprintf(conn, "HTTP/1.1 429 Too Many Requests\r\nConnection: close\r\nX-Karibako-Result: service-request-limit\r\nRetry-After: %d\r\nContent-Length: 0\r\n\r\n", seconds)
	return errors.Join(errors.New("service request limit reached"), err)
}

// Parse headers separately from the body. ReadRequest has no header-size limit
// of its own, and the guest controls both header length and framing.
func readRequest(br *bufio.Reader) (*http.Request, error) {
	var headers bytes.Buffer
	for {
		line, err := br.ReadSlice('\n')
		if err != nil || headers.Len()+len(line) > headerLimit || !bytes.HasSuffix(line, []byte("\r\n")) {
			return nil, errors.New("invalid or oversized HTTP request headers")
		}
		headers.Write(line)
		if len(line) == 2 {
			break
		}
	}
	req, err := http.ReadRequest(bufio.NewReader(&headers))
	if err != nil {
		return nil, err
	}
	if req.Proto != "HTTP/1.1" || req.Host == "" || req.ContentLength < 0 || len(req.TransferEncoding) > 0 || req.Header.Get("Upgrade") != "" || req.Header.Get("Expect") != "" || req.Header.Get("Trailer") != "" {
		return nil, errors.New("unsupported HTTP request framing")
	}
	return req, nil
}

// A yamux Close is a half-close. Its read and write deadlines interrupt I/O
// even if the guest keeps its side of the stream open.
func setStreamDeadline(ctx context.Context, conn io.ReadWriteCloser) error {
	if stream, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
		deadline, _ := ctx.Deadline()
		return stream.SetDeadline(deadline)
	}
	return nil
}

// Serve owns conn. The guest selects a granted service by name.
func Serve(conn io.ReadWriteCloser, grants map[string]Grant) error {
	return ServeWithLookup(conn, func(name string) (Grant, bool) {
		grant, ok := grants[name]
		return grant, ok
	})
}

// ServeWithLookup consults the current instance bindings at request admission.
func ServeWithLookup(conn io.ReadWriteCloser, lookup func(string) (Grant, bool)) error {
	return ServeObserved(conn, lookup, nil)
}

// Observation contains aggregate inputs only. It never includes request headers,
// endpoint paths, body content, or upstream diagnostics.
type Observation struct {
	Service       string
	Denied        bool
	Busy          bool // rejected because every broker slot was in use
	RequestBytes  int64
	ResponseBytes int64
	Elapsed       time.Duration
}

func ServeObserved(conn io.ReadWriteCloser, lookup func(string) (Grant, bool), observe func(Observation)) error {
	defer conn.Close()
	preamble, endPreamble := context.WithTimeout(context.Background(), 3*time.Second)
	defer endPreamble()
	if err := setStreamDeadline(preamble, conn); err != nil {
		return err
	}
	br := bufio.NewReaderSize(conn, headerLimit)
	line, err := br.ReadSlice('\n')
	if err != nil || len(line) > 33 {
		return reject(conn, 400, errors.New("invalid service preamble"))
	}
	id := string(line[:len(line)-1])
	observed := Observation{Service: id}
	started := time.Now()
	if observe != nil {
		defer func() {
			observed.Elapsed = time.Since(started)
			observe(observed)
		}()
	}
	deny := func(status int, err error) error {
		observed.Denied = true
		return reject(conn, status, err)
	}
	g, ok := lookup(id)
	if !ok || g.Name != id {
		return deny(403, errors.New("service is not granted"))
	}
	if !g.ExpiresAt.IsZero() && !time.Now().Before(g.ExpiresAt) {
		return deny(403, errors.New("service grant expired"))
	}
	if g.OpenDevice != nil {
		if err := admitRequest(conn, g); err != nil {
			observed.Denied = true
			return err
		}
		return streamDevice(conn, br, g.OpenDevice, g.ExpiresAt, &observed)
	}
	if err := g.Validate(); err != nil {
		return deny(403, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), streamLifetime)
	defer cancel()
	if err := setStreamDeadline(ctx, conn); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		observed.Busy = true
		_, err := io.WriteString(conn, "HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\nX-Karibako-Result: broker-busy\r\nRetry-After: 1\r\nContent-Length: 0\r\n\r\n")
		return errors.Join(errors.New("service broker is busy"), err)
	}
	if !g.ExpiresAt.IsZero() {
		var end context.CancelFunc
		ctx, end = context.WithDeadline(ctx, g.ExpiresAt)
		defer end()
		if err := setStreamDeadline(ctx, conn); err != nil {
			return err
		}
		stopExpiry := context.AfterFunc(ctx, func() { conn.Close() })
		defer stopExpiry()
	}
	req, err := readRequest(br)
	if err != nil {
		return deny(400, err)
	}
	target, allowed := g.target(req)
	if !allowed {
		return deny(403, errors.New("method or resource is not granted"))
	}
	if req.ContentLength > requestLimit {
		return deny(413, errors.New("service request body exceeds limit"))
	}
	if req.Method != "POST" && req.ContentLength != 0 {
		return deny(400, errors.New("unexpected request body"))
	}
	payload := make([]byte, int(req.ContentLength))
	n, err := io.ReadFull(br, payload)
	observed.RequestBytes = int64(n)
	if err != nil {
		return deny(400, err)
	}
	up, err := http.NewRequestWithContext(ctx, req.Method, target, bytes.NewReader(payload))
	if err != nil {
		return reject(conn, 502, err)
	}
	if req.Method == "POST" {
		up.Header.Set("Content-Type", "application/octet-stream")
	}
	// HTTP headers and body may have arrived after the grant was withdrawn.
	if _, ok := lookup(id); !ok {
		return deny(403, errors.New("service is not granted"))
	}
	if err := admitRequest(conn, g); err != nil {
		observed.Denied = true
		return err
	}
	rt := transport
	if g.AllowLinkLocal {
		rt = linkLocalTransport
	}
	resp, err := rt.RoundTrip(up)
	if err != nil {
		return reject(conn, 502, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || (resp.StatusCode >= 300 && resp.StatusCode < 400) || resp.ContentLength > responseLimit {
		return reject(conn, 502, errors.New("upstream sent an unsupported response"))
	}
	reply := http.Response{StatusCode: resp.StatusCode, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Close: true, Request: req, ContentLength: resp.ContentLength}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		reply.Header.Set("Content-Type", ct)
	}
	if req.Method != "HEAD" {
		b, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
		if err != nil || len(b) > responseLimit {
			return reject(conn, 502, errors.New("incomplete or oversized upstream response"))
		}
		observed.ResponseBytes = int64(len(b))
		reply.ContentLength = observed.ResponseBytes
		reply.Body = io.NopCloser(bytes.NewReader(b))
	}
	return reply.Write(conn)
}
