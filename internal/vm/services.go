//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/junzhengca/karibako/internal/broker"
	"github.com/junzhengca/karibako/internal/project"
)

// Freeze the checked-out project's grants at creation. A stop/start rechecks the
// owner's current policy and never enables additional services for an old disk.
func (s Store) serveServices(mux *yamux.Session, sp Spec, dir string) {
	if len(sp.Services) == 0 {
		return
	}
	current, err := project.LoadFrom(sp.Repo, s.Home, sp.ConfigPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "service grants disabled:", err)
		current.Services = nil
	}
	grants := make(map[string]broker.Grant)
	for _, saved := range sp.Services {
		for _, service := range current.Services {
			if reflect.DeepEqual(saved, service) {
				grants[saved.Name] = broker.Grant{Name: saved.Name, Kind: saved.Kind, Endpoint: saved.Endpoint, Methods: saved.Methods}
			}
		}
	}
	key, err := os.ReadFile(filepath.Join(dir, "service.key"))
	if err != nil || len(key) != 64 {
		key = nil
	}
	slots := make(chan struct{}, 8)
	for {
		stream, err := mux.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer stream.Close()
				if len(key) == 64 && authenticateService(stream, key) {
					_ = broker.Serve(stream, grants)
				}
			}()
		default:
			stream.Close()
		}
	}
}

// The private token in the seed binds guest-initiated requests to this VM even
// if another local process reaches the loopback transport before QEMU does.
func authenticateService(stream net.Conn, key []byte) bool {
	_ = stream.SetReadDeadline(time.Now().Add(3 * time.Second))
	credential := make([]byte, len(key)+1)
	_, err := io.ReadFull(stream, credential)
	_ = stream.SetReadDeadline(time.Time{})
	return err == nil && credential[len(key)] == '\n' && subtle.ConstantTimeCompare(credential[:len(key)], key) == 1
}
