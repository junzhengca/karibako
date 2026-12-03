//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import "github.com/junzhengca/karibako/internal/workspace"

func comparePlanManifest(o options) map[string]any {
	comparison := map[string]any{"path": "karibako.toml"}
	commit, data, err := workspace.ReadRefManifest(o.repo, o.ref)
	if commit != "" {
		comparison["commit"] = commit
	}
	if err != nil {
		comparison["unavailable"] = err.Error()
		return comparison
	}
	comparison["ref_manifest_present"] = data != nil
	diff, err := o.config.CompareManifest(data)
	if err != nil {
		comparison["unavailable"] = err.Error()
		return comparison
	}
	comparison["differences"] = diff
	return comparison
}
