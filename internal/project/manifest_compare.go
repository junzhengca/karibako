package project

import (
	"maps"
	"reflect"
	"slices"
)

type declarationDifference struct {
	Active any `json:"active"`
	Ref    any `json:"ref"`
}

// CompareManifest compares declarations without resolving packs or granting
// services from the historical manifest.
func (c Config) CompareManifest(data []byte) (map[string]declarationDifference, error) {
	var ref manifest
	if data != nil {
		if err := decodeManifest("karibako.toml in selected commit", data, "", &ref); err != nil {
			return nil, err
		}
	}
	active := c.manifest
	diff := map[string]declarationDifference{}
	if !slices.EqualFunc(active.Hooks.Setup, ref.Hooks.Setup, slices.Equal[[]string]) {
		diff["setup"] = declarationDifference{active.Hooks.Setup, ref.Hooks.Setup}
	}
	if !maps.EqualFunc(active.Tasks, ref.Tasks, reflect.DeepEqual) {
		diff["tasks"] = declarationDifference{active.Tasks, ref.Tasks}
	}
	if c.Profile != "" {
		var refProfile any
		if profile, exists := ref.Profiles[c.Profile]; exists {
			refProfile = profile
		}
		if profile := active.Profiles[c.Profile]; !reflect.DeepEqual(profile, refProfile) {
			diff["profile"] = declarationDifference{profile, refProfile}
		}
	}
	if !slices.EqualFunc(active.Packs, ref.Packs, func(a, b PackPin) bool {
		return a.Name == b.Name && a.Version == b.Version && a.SHA256 == b.SHA256 && slices.Equal(a.Components, b.Components)
	}) {
		diff["packs"] = declarationDifference{active.Packs, ref.Packs}
	}
	if !slices.EqualFunc(active.Services, ref.Services, func(a, b Service) bool { return reflect.DeepEqual(a, b) }) {
		diff["services"] = declarationDifference{active.Services, ref.Services}
	}
	if !maps.Equal(active.Forwards, ref.Forwards) {
		diff["forwards"] = declarationDifference{active.Forwards, ref.Forwards}
	}
	return diff, nil
}
