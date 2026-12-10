package vm

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/junzhengca/karibako/internal/broker"
)

type serviceMetrics struct {
	Calls         uint64 `json:"calls"`
	Denials       uint64 `json:"denials"`
	Busy          uint64 `json:"busy"`
	RequestBytes  uint64 `json:"request_bytes"`
	ResponseBytes uint64 `json:"response_bytes"`
	ElapsedNS     uint64 `json:"elapsed_ns"`
}

type serviceUsageState struct {
	Version    int                       `json:"version"`
	InstanceID string                    `json:"instance_id"`
	Services   map[string]serviceMetrics `json:"services"`
}

type serviceUsageLog struct {
	path, id string
	known    map[string]bool
	mu       sync.Mutex
}

func newServiceUsageLog(dir string, sp Spec) *serviceUsageLog {
	log := &serviceUsageLog{path: filepath.Join(dir, "service-usage.json"), id: sp.ID, known: make(map[string]bool)}
	for _, service := range sp.Services {
		log.known[service.Name] = true
	}
	return log
}

func readServiceUsage(path, id string) (serviceUsageState, error) {
	state := serviceUsageState{Version: 1, InstanceID: id, Services: make(map[string]serviceMetrics)}
	if err := readJSON(path, &state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return state, err
	}
	if state.Version != 1 || state.InstanceID != id || state.Services == nil {
		return state, errors.New("invalid or unsupported service usage record")
	}
	return state, nil
}

func (l *serviceUsageLog) record(event broker.Observation) {
	// Unrecognized names never create rows or consume application state.
	if !l.known[event.Service] {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	state, err := readServiceUsage(l.path, l.id)
	if err == nil {
		metrics := state.Services[event.Service]
		metrics.Calls++
		if event.Denied {
			metrics.Denials++
		}
		if event.Busy {
			metrics.Busy++
		}
		metrics.RequestBytes += uint64(event.RequestBytes)
		metrics.ResponseBytes += uint64(event.ResponseBytes)
		metrics.ElapsedNS += uint64(event.Elapsed.Nanoseconds())
		state.Services[event.Service] = metrics
		err = writeJSON(l.path, state)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "record host service usage:", err)
	}
}

type serviceUsageRow struct {
	Instance   string `json:"instance"`
	InstanceID string `json:"instance_id"`
	Service    string `json:"service"`
	serviceMetrics
}

// ServiceUsage reads host-only aggregate counters without contacting a guest.
func (s Store) ServiceUsage(name string) ([]serviceUsageRow, error) {
	var names []string
	if name != "" {
		names = []string{name}
	} else {
		entries, err := os.ReadDir(filepath.Join(s.Home, "instances"))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() && ValidName(entry.Name()) {
				names = append(names, entry.Name())
			}
		}
	}
	report := []serviceUsageRow{}
	for _, name := range names {
		sp, err := s.Read(name)
		if err != nil {
			return nil, err
		}
		dir, _ := s.Dir(name)
		log := newServiceUsageLog(dir, sp)
		state, err := readServiceUsage(log.path, sp.ID)
		if err != nil {
			return nil, fmt.Errorf("read service usage for %s: %w", name, err)
		}
		for _, service := range slices.Sorted(maps.Keys(log.known)) {
			report = append(report, serviceUsageRow{name, sp.ID, service, state.Services[service]})
		}
	}
	return report, nil
}
