package project

import (
	"fmt"
	"slices"
	"strings"
)

type locatedGrant struct {
	grant
	entry           int
	checkoutMatches bool
}

func (g locatedGrant) differences(request Service) []string {
	var fields []string
	if !g.checkoutMatches {
		fields = append(fields, "repo (checkout path)")
	}
	if g.Kind != request.Kind {
		fields = append(fields, "kind")
	}
	if g.Port != request.Port {
		fields = append(fields, fmt.Sprintf("port (requested %d, granted %d)", request.Port, g.Port))
	}
	if slices.ContainsFunc(request.Methods, func(method string) bool { return !slices.Contains(g.Methods, method) }) {
		fields = append(fields, "methods (some requested methods are unavailable)")
	}
	if g.Image != request.Image {
		fields = append(fields, "image")
	}
	if g.Runtime != request.Runtime {
		fields = append(fields, "runtime")
	}
	if g.Device != request.Device {
		fields = append(fields, "device_type")
	}
	return fields
}

// Only show rule positions and safe field descriptions, never credentials or
// address strings from a grant that the requested service cannot use.
func grantMismatch(path string, request Service, candidates []locatedGrant) error {
	if len(candidates) == 0 {
		return fmt.Errorf("no matching host grant for service %q: no named [[grants]] entry in %s", request.Name, path)
	}
	details := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		details = append(details, fmt.Sprintf("%s [[grants]] entry %d differs in %s", path, candidate.entry, strings.Join(candidate.differences(request), ", ")))
	}
	return fmt.Errorf("no matching host grant for service %q:\n%s", request.Name, strings.Join(details, "\n"))
}
