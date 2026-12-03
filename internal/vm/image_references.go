//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type ImageReference struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	InstanceID string `json:"instance_id,omitempty"`
	Backing    string `json:"backing,omitempty"`
	Problem    string `json:"problem,omitempty"`
}

type ImageReferenceReport struct {
	SHA256      string           `json:"sha256"`
	CachedPaths []string         `json:"cached_paths"`
	References  []ImageReference `json:"references"`
	Unknown     []ImageReference `json:"unknown"`
	Reclaimable bool             `json:"reclaimable"`
}

type imageReferenceIndex struct {
	cached     map[string][]string
	references map[string][]ImageReference
	unknown    []ImageReference
}

func imageDigest(value string) (string, error) {
	if _, err := hex.DecodeString(value); err != nil || len(value) != 64 {
		return "", errors.New("image digest must be a 64-character SHA-256")
	}
	return strings.ToLower(value), nil
}

// ImageReferences reports all known consumers of one digest and any unresolved consumers.
func (s Store) ImageReferences(ctx context.Context, digest string) (ImageReferenceReport, error) {
	value, err := imageDigest(digest)
	if err != nil {
		return ImageReferenceReport{}, err
	}
	lock, err := s.LockImages(ctx)
	if err != nil {
		return ImageReferenceReport{}, err
	}
	defer lock.Close()
	index, err := s.scanImageReferences(ctx)
	if err != nil {
		return ImageReferenceReport{}, err
	}
	return ImageReferenceReport{
		SHA256: value, CachedPaths: append([]string{}, index.cached[value]...),
		References: append([]ImageReference{}, index.references[value]...),
		Unknown:    append([]ImageReference{}, index.unknown...), Reclaimable: index.reclaimable(value),
	}, nil
}

func (index imageReferenceIndex) reclaimable(digest string) bool {
	return len(index.cached[digest]) != 0 && len(index.references[digest]) == 0 && len(index.unknown) == 0
}

func (index *imageReferenceIndex) uncertain(kind, name string, err error) {
	index.unknown = append(index.unknown, ImageReference{Kind: kind, Name: name, Problem: err.Error()})
}

func (s Store) scanImageReferences(ctx context.Context) (imageReferenceIndex, error) {
	index := imageReferenceIndex{cached: make(map[string][]string), references: make(map[string][]ImageReference)}
	images := filepath.Join(s.Home, "images")
	cached := make(map[string]string)
	var img string
	inspectTool := func() (string, error) {
		if img == "" {
			var err error
			img, err = tool("qemu-img")
			if err != nil {
				return "", err
			}
		}
		return img, nil
	}
	err := filepath.WalkDir(images, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == images && errors.Is(err, os.ErrNotExist) {
				return nil
			}
			index.uncertain("cache", path, err)
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == images && !entry.IsDir() {
			index.uncertain("cache", path, errors.New("image cache is not an ordinary directory"))
			return nil
		}
		if path != images && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".qcow2") {
			return nil
		}
		digest, err := preparedImageDigest(path, false)
		if err != nil {
			index.uncertain("cache", path, err)
			return nil
		}
		qemuImg, err := inspectTool()
		if err != nil {
			return err
		}
		if _, err := inspectStandaloneBase(qemuImg, path); err != nil {
			index.uncertain("cache", path, err)
			return nil
		}
		cached[filepath.Clean(path)] = digest
		index.cached[digest] = append(index.cached[digest], path)
		return nil
	})
	if err != nil {
		return index, err
	}
	instances, err := os.ReadDir(filepath.Join(s.Home, "instances"))
	if err != nil {
		return index, err
	}
	for _, entry := range instances {
		if err := ctx.Err(); err != nil {
			return index, err
		}
		name := entry.Name()
		if !ValidName(name) {
			continue
		}
		sp, err := s.Read(name)
		if err != nil {
			index.uncertain("overlay", name, err)
			continue
		}
		dir, _ := s.Dir(name)
		running, err := runningLockHeld(filepath.Join(dir, "running.lock"))
		if err != nil {
			index.uncertain("active-supervisor", name, err)
		}
		qemuImg, err := inspectTool()
		if err != nil {
			return index, err
		}
		info, err := inspectQCOW(qemuImg, filepath.Join(dir, "disk.qcow2"), "-U")
		if err != nil {
			index.uncertain("overlay", name, err)
			continue
		}
		path := filepath.Clean(info.Backing)
		digest := cached[path]
		if !filepath.IsAbs(path) || info.BackingFormat != "qcow2" || info.Specific.Data.DataFile != "" || digest == "" {
			index.uncertain("overlay", name, fmt.Errorf("cannot identify cached backing image %q", info.Backing))
			continue
		}
		ref := ImageReference{Kind: "overlay", Name: name, InstanceID: sp.ID, Backing: path}
		index.references[digest] = append(index.references[digest], ref)
		if running {
			ref.Kind = "active-supervisor"
			index.references[digest] = append(index.references[digest], ref)
		}
	}
	checkpoints := filepath.Join(s.Home, "checkpoints")
	entries, err := os.ReadDir(checkpoints)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		index.uncertain("checkpoint", checkpoints, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !ValidName(name) {
			continue
		}
		var checkpoint checkpointManifest
		if err := readJSON(filepath.Join(checkpoints, name, "checkpoint.json"), &checkpoint); err != nil {
			index.uncertain("checkpoint", name, err)
			continue
		}
		digest, err := imageDigest(checkpoint.Backing.SHA256)
		ref := filepath.FromSlash(checkpoint.Backing.Path)
		if err != nil || checkpoint.Name != name || checkpoint.Version != checkpointVersion || !filepath.IsLocal(ref) {
			index.uncertain("checkpoint", name, errors.New("cannot identify checkpoint backing digest"))
			continue
		}
		path := filepath.Join(images, ref)
		if current := cached[path]; current != "" && current != digest {
			index.uncertain("checkpoint", name, fmt.Errorf("cached backing %s SHA-256 differs from the recorded digest", path))
		}
		index.references[digest] = append(index.references[digest], ImageReference{Kind: "checkpoint", Name: name, InstanceID: checkpoint.Source.ID, Backing: path})
	}
	return index, ctx.Err()
}
