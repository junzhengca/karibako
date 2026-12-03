package project

import (
	"fmt"
	"maps"
)

type manifestResources struct {
	CPUs      *int `toml:"vcpus" json:"vcpus,omitempty"`
	MemoryMiB *int `toml:"memory_mib" json:"memory_mib,omitempty"`
	DiskGiB   *int `toml:"disk_gib" json:"disk_gib,omitempty"`
}

type manifestProfile struct {
	Resources manifestResources `toml:"resources" json:"resources"`
	Tasks     map[string]any    `toml:"tasks" json:"tasks,omitempty"`
}

func (c *Config) applyProfile(project manifest, name string) (map[string]any, error) {
	var profile manifestProfile
	if name != "" {
		var exists bool
		profile, exists = project.Profiles[name]
		if !exists {
			return nil, fmt.Errorf("unknown project profile %q", name)
		}
		c.Profile = name
		c.ResourceSources = make(map[string]string, 3)
	}
	for _, value := range []struct {
		key     string
		target  *int
		project *int
		profile *int
	}{
		{"cpus", &c.CPUs, project.Resources.CPUs, profile.Resources.CPUs},
		{"memory_mib", &c.MemoryMiB, project.Resources.MemoryMiB, profile.Resources.MemoryMiB},
		{"disk_gib", &c.DiskGiB, project.Resources.DiskGiB, profile.Resources.DiskGiB},
	} {
		source := "default"
		if value.project != nil {
			*value.target, source = *value.project, "project"
		}
		if value.profile != nil {
			*value.target, source = *value.profile, "profile"
		}
		if c.ResourceSources != nil {
			c.ResourceSources[value.key] = source
		}
	}
	tasks := project.Tasks
	if len(profile.Tasks) != 0 {
		tasks = make(map[string]any, len(project.Tasks)+len(profile.Tasks))
		maps.Copy(tasks, project.Tasks)
		maps.Copy(tasks, profile.Tasks)
	}
	return tasks, nil
}
