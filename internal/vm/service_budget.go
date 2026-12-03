package vm

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

type budgetWindow struct {
	End  time.Time `json:"end"`
	Used int       `json:"used"`
}

type serviceRequestBudgets struct {
	path string
	mu   sync.Mutex
}

// Each instance owns its own allowances. The supervisor's running lock ensures
// it is the only process updating the persisted windows for that instance.
func (b *serviceRequestBudgets) take(name string, limit int, window time.Duration, now time.Time) (time.Duration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := struct {
		Version int                     `json:"version"`
		Windows map[string]budgetWindow `json:"windows"`
	}{Version: 1, Windows: make(map[string]budgetWindow)}
	if err := readJSON(b.path, &state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("read service request budget: %w", err)
	}
	if state.Version != 1 || state.Windows == nil {
		return 0, errors.New("unsupported service request budget record")
	}
	current, exists := state.Windows[name]
	if exists && (current.End.IsZero() || current.Used < 0) {
		return 0, errors.New("invalid service request budget window")
	}
	if !exists || !now.Before(current.End) {
		current = budgetWindow{End: now.Truncate(window).Add(window)}
	}
	if current.Used >= limit {
		return current.End.Sub(now), nil
	}
	current.Used++
	state.Windows[name] = current
	if err := writeJSON(b.path, state); err != nil {
		return 0, fmt.Errorf("record service request budget: %w", err)
	}
	return 0, nil
}
