package vm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type ManagedForward struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	HostPort  int    `json:"host_port"`
	Guest     string `json:"guest"`
	GuestPort int    `json:"guest_port"`
}

type activeForward struct {
	ManagedForward
	cancel   context.CancelFunc
	listener *net.TCPListener
	done     chan struct{}
}

type managedForwards struct {
	ready   <-chan struct{}
	connect func(context.Context) (*ssh.Client, error)

	mu     sync.Mutex
	closed bool
	active map[string]*activeForward
	relays sync.WaitGroup
}

func (m *managedForwards) open(ctx context.Context, label string, hostPort, guestPort int) (ManagedForward, error) {
	if !ValidName(label) || hostPort < 0 || hostPort > 65535 || guestPort < 1 || guestPort > 65535 {
		return ManagedForward{}, errors.New("invalid managed forward name or ports")
	}
	select {
	case <-m.ready:
	default:
		return ManagedForward{}, errors.New("sandbox bridge is not ready")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ManagedForward{}, errors.New("sandbox is stopping")
	}
	for _, active := range m.active {
		if active.Name == label {
			return ManagedForward{}, fmt.Errorf("managed forward %q already exists", label)
		}
	}
	connect, cancelConnect := context.WithTimeout(ctx, 2*time.Second)
	defer cancelConnect()
	client, err := m.connect(connect)
	if err != nil {
		return ManagedForward{}, err
	}
	listener, err := listenForward(hostPort)
	if err != nil {
		client.Close()
		return ManagedForward{}, err
	}
	relay, cancel := context.WithCancel(context.Background())
	result := ManagedForward{
		ID: newID(), Name: label, Host: listener.Addr().String(), HostPort: listener.Addr().(*net.TCPAddr).Port,
		Guest: net.JoinHostPort("127.0.0.1", strconv.Itoa(guestPort)), GuestPort: guestPort,
	}
	entry := &activeForward{ManagedForward: result, cancel: cancel, listener: listener, done: make(chan struct{})}
	m.active[result.ID] = entry
	m.relays.Go(func() {
		defer close(entry.done)
		defer cancel()
		_ = serveForward(relay, listener, client, guestPort)
		m.mu.Lock()
		delete(m.active, result.ID)
		m.mu.Unlock()
	})
	return result, nil
}

func (m *managedForwards) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, entry := range m.active {
		entry.stop()
	}
}

func (m *managedForwards) close() {
	m.stopAll()
	m.relays.Wait()
}

func (f *activeForward) stop() {
	f.cancel()
	_ = f.listener.Close()
}

func (m *managedForwards) list() []ManagedForward {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]ManagedForward, 0, len(m.active))
	for _, entry := range m.active {
		rows = append(rows, entry.ManagedForward)
	}
	slices.SortFunc(rows, func(a, b ManagedForward) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

func (m *managedForwards) remove(ctx context.Context, id string) error {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return errors.New("managed forward handle must contain 32 hexadecimal characters")
	}
	m.mu.Lock()
	entry := m.active[strings.ToLower(id)]
	if entry == nil {
		m.mu.Unlock()
		return fmt.Errorf("no active managed forward with handle %s", id)
	}
	entry.stop()
	m.mu.Unlock()
	select {
	case <-entry.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *managedForwards) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.list())
		return
	case http.MethodDelete:
		if err := m.remove(r.Context(), r.URL.Query().Get("id")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	host, hostErr := strconv.Atoi(q.Get("host_port"))
	guest, guestErr := strconv.Atoi(q.Get("guest_port"))
	if hostErr != nil || guestErr != nil {
		http.Error(w, "invalid managed forward ports", http.StatusBadRequest)
		return
	}
	result, err := m.open(r.Context(), q.Get("name"), host, guest)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

// OpenManagedForward asks the supervisor to own a named loopback listener.
func (s Store) OpenManagedForward(sp Spec, label string, hostPort, guestPort int) (ManagedForward, error) {
	var result ManagedForward
	params := url.Values{
		"name": {label}, "host_port": {strconv.Itoa(hostPort)}, "guest_port": {strconv.Itoa(guestPort)},
	}
	err := s.managedForwardRequest(sp, http.MethodPost, params, &result)
	return result, err
}

func (s Store) ListManagedForwards(sp Spec) ([]ManagedForward, error) {
	var result []ManagedForward
	err := s.managedForwardRequest(sp, http.MethodGet, make(url.Values), &result)
	return result, err
}

func (s Store) StopManagedForward(sp Spec, id string) error {
	return s.managedForwardRequest(sp, http.MethodDelete, url.Values{"id": {id}}, nil)
}

func (s Store) managedForwardRequest(sp Spec, method string, params url.Values, out any) error {
	info, err := s.runtime(sp)
	if err != nil {
		return fmt.Errorf("managed forward requires a running sandbox: %w", err)
	}
	params.Set("instance", sp.ID)
	resp, err := controlRequest(info, method, "/forwards?"+params.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return errors.New("running supervisor does not support managed forwards")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("managed forward: %s (%s)", strings.TrimSpace(string(msg)), resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}
