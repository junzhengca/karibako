package project

import "errors"

type PackDiskBudget struct {
	Pack          string `toml:"-" json:"pack"`
	UnpackedBytes int64  `toml:"unpacked_bytes" json:"unpacked_bytes"`
	MinFreeBytes  int64  `toml:"min_free_bytes" json:"min_free_bytes"`
}

func (b PackDiskBudget) RequiredBytes() int64 {
	return max(b.UnpackedBytes, b.MinFreeBytes)
}

func (r packRecipe) validateDiskBudget() error {
	if r.Disk == nil {
		return nil
	}
	if r.Disk.UnpackedBytes < 0 || r.Disk.MinFreeBytes < 0 {
		return errors.New("disk sizes require nonnegative byte counts")
	}
	if r.Disk.RequiredBytes() > 0 && len(r.Setup) == 0 {
		return errors.New("disk budget needs a pack setup command")
	}
	return nil
}
