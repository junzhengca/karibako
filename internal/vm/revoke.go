//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/junzhengca/karibako/internal/broker"
)

type serviceBindings struct {
	mu     sync.RWMutex
	grants map[string]broker.Grant
}

func (b *serviceBindings) lookup(name string) (broker.Grant, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	grant, ok := b.grants[name]
	return grant, ok
}

func (s Store) revokeService(sp Spec, name string, bindings *serviceBindings) error {
	lock, err := s.SessionLock(sp.Name)
	if err != nil {
		return err
	}
	defer lock.Close()

	bindings.mu.Lock()
	defer bindings.mu.Unlock()
	current, err := s.Read(sp.Name)
	if err != nil {
		return err
	}
	if current.ID != sp.ID {
		return errors.New("sandbox identity changed")
	}
	for i, service := range current.Services {
		if service.Name != name {
			continue
		}
		if service.Port != 0 {
			// No checkout may request port 0, so older supervisors also deny
			// the binding on restart. Keep worker metadata for iOS cleanup.
			current.Services[i].Port = 0
			dir, _ := s.Dir(sp.Name)
			if err := writeSpec(filepath.Join(dir, "instance.json"), current); err != nil {
				return err
			}
		}
		delete(bindings.grants, name)
		return nil
	}
	return fmt.Errorf("sandbox has no service binding %q", name)
}

// RevokeService targets an immutable instance ID even if its name is reused.
func (s Store) RevokeService(id, binding string) error {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return errors.New("instance ID must contain 32 hexadecimal characters")
	}
	if binding == "" {
		return errors.New("service binding name is required")
	}
	entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !ValidName(entry.Name()) {
			continue
		}
		sp, err := s.Read(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if sp.ID == id {
			return s.requestServiceRevocation(sp, binding)
		}
	}
	return fmt.Errorf("no sandbox with instance ID %q", id)
}

func (s Store) requestServiceRevocation(sp Spec, binding string) error {
	info, err := s.runtime(sp)
	if err != nil {
		return fmt.Errorf("service revocation needs a running supervisor for %s: %w", sp.Name, err)
	}
	query := url.Values{"instance": {sp.ID}, "binding": {binding}}
	resp, err := controlRequest(info, http.MethodPost, "/revoke-service?"+query.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return errors.New("the running supervisor does not support service revocation; restart this sandbox with the current Karibako CLI")
	default:
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("revoke service binding %q: %s (%s)", binding, strings.TrimSpace(string(detail)), resp.Status)
	}
}
