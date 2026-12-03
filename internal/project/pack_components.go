package project

import (
	"fmt"
	"maps"
	"slices"
)

type packComponent struct {
	Files    []string `toml:"files"`
	Requires []string `toml:"requires"`
}

func (r packRecipe) componentPaths() (map[string]bool, error) {
	paths := make(map[string]bool)
	if len(r.Components) == 0 {
		return paths, nil
	}
	available := make(map[string]bool)
	for _, file := range r.Files {
		available[file.Path] = true
	}
	for _, variant := range r.Variants {
		for _, file := range variant.Files {
			available[file.Path] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Components)) {
		component := r.Components[name]
		if !validName.MatchString(name) {
			return nil, fmt.Errorf("invalid pack component name %q", name)
		}
		for _, requirement := range component.Requires {
			if _, ok := r.Components[requirement]; !ok {
				return nil, fmt.Errorf("pack component %q requires unknown component %q", name, requirement)
			}
		}
		for _, path := range component.Files {
			if !available[path] {
				return nil, fmt.Errorf("pack component %q references undeclared file %q", name, path)
			}
			paths[path] = true
		}
	}
	return paths, nil
}

func (r packRecipe) selectPayloads(guestOS, guestArch string, requested []string) ([]packFile, []string, error) {
	files, err := r.filesFor(guestOS, guestArch)
	if err != nil {
		return nil, nil, err
	}
	if len(r.Components) == 0 && len(requested) == 0 {
		return files, nil, nil
	}
	optional, err := r.componentPaths()
	if err != nil {
		return nil, nil, err
	}
	if len(requested) == 0 {
		return files, slices.Sorted(maps.Keys(r.Components)), nil
	}
	queue := slices.Clone(requested)
	selected := make(map[string]bool)
	included := make(map[string]bool)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if selected[name] {
			continue
		}
		component, ok := r.Components[name]
		if !ok {
			return nil, nil, fmt.Errorf("unknown pack component %q", name)
		}
		selected[name] = true
		queue = append(queue, component.Requires...)
		for _, path := range component.Files {
			included[path] = true
		}
	}
	var payloads []packFile
	for _, file := range files {
		if !optional[file.Path] || included[file.Path] {
			payloads = append(payloads, file)
		}
	}
	return payloads, slices.Sorted(maps.Keys(selected)), nil
}
