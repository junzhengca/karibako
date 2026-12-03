package workspace

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/gitformat"
)

const (
	packetManifestName = "manifest.json"
	packetPatchName    = "change.patch"
	packetReceiptName  = "receipt.json"
	packetArtifacts    = "artifacts/"
	maxPacketManifest  = 16 << 20
	maxPacketArchive   = maxTransfer + 64<<20
)

type ReviewPacketFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}

type ReviewPacketManifest struct {
	Version    int                `json:"version"`
	Name       string             `json:"name"`
	Generation string             `json:"generation"`
	Base       string             `json:"base_commit"`
	Head       string             `json:"head_commit"`
	Files      []ReviewPacketFile `json:"files"`
}

func CreateReviewPacket(state, name, generation, dest string, artifacts []string) (ReviewPacketManifest, error) {
	var manifest ReviewPacketManifest
	seen := map[string]bool{}
	for _, path := range artifacts {
		if err := ValidateWorkspacePath(path); err != nil {
			return manifest, fmt.Errorf("invalid review artifact path %q", path)
		}
		if seen[strings.ToUpper(path)] {
			return manifest, fmt.Errorf("duplicate review artifact %q", path)
		}
		seen[strings.ToUpper(path)] = true
	}
	if len(artifacts) > maxEntries {
		return manifest, errors.New("too many review artifacts")
	}
	if _, err := os.Lstat(dest); err == nil {
		return manifest, fmt.Errorf("review packet already exists: %w", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return manifest, err
	}
	saved, err := readVerifiedExport(state, name, generation)
	if err != nil {
		return manifest, err
	}
	if !validPacketGitOID(saved.InitialHEAD) || !validPacketGitOID(saved.Head) || len(saved.InitialHEAD) != len(saved.Head) {
		return manifest, errors.New("review packet needs a commit export with a recorded input")
	}
	manifest = ReviewPacketManifest{
		Version: 1, Name: name, Generation: generation, Base: saved.InitialHEAD, Head: saved.Head,
	}
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".karibako-review-*")
	if err != nil {
		return manifest, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "packet.zip")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return manifest, err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	remaining := int64(maxTransfer)
	add := func(name string, write func(io.Writer) error) error {
		entry, err := z.Create(name)
		if err != nil {
			return err
		}
		hash := sha256.New()
		file := &quota{w: io.MultiWriter(entry, hash), left: remaining}
		if err := write(file); err != nil {
			return err
		}
		manifest.Files = append(manifest.Files, ReviewPacketFile{
			Path: name, Size: remaining - file.left, SHA256: hex.EncodeToString(hash.Sum(nil)),
		})
		remaining = file.left
		return nil
	}
	if err := add(packetReceiptName, func(w io.Writer) error {
		path := filepath.Join(state, "exports", name, generation, "receipt.json")
		return copyPacketSource(w, path)
	}); err != nil {
		return manifest, err
	}
	if manifest.Files[0].SHA256 != generation || manifest.Files[0].Size > 8<<20 {
		return manifest, errors.New("saved receipt changed while building the review packet")
	}
	stage := stagingPath(state, gitformat.FromOID(saved.Head))
	if err := add(packetPatchName, func(w io.Writer) error {
		return hostGit(stage, []string{
			"--no-pager", "diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--color=never", manifest.Base, manifest.Head, "--",
		}, nil, w)
	}); err != nil {
		return manifest, err
	}
	for _, selected := range slices.Sorted(slices.Values(artifacts)) {
		copyPath := filepath.Join(dir, "artifact")
		if err := FetchArtifact(state, name, generation, selected, copyPath, false); err != nil {
			return manifest, err
		}
		if err := add(packetArtifacts+selected, func(w io.Writer) error { return copyPacketSource(w, copyPath) }); err != nil {
			return manifest, err
		}
		if err := os.Remove(copyPath); err != nil {
			return manifest, err
		}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, err
	}
	if len(raw) > maxPacketManifest {
		return manifest, errors.New("review packet manifest exceeds size limit")
	}
	entry, err := z.Create(packetManifestName)
	if err != nil {
		return manifest, err
	}
	if _, err := entry.Write(raw); err != nil {
		return manifest, err
	}
	if err := errors.Join(z.Close(), f.Sync(), f.Close()); err != nil {
		return manifest, err
	}
	if err := os.Link(path, dest); err == nil || errors.Is(err, os.ErrExist) {
		return manifest, err
	}
	return manifest, copyExclusive(path, dest)
}

func copyPacketSource(w io.Writer, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("review packet source is not a regular file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return errors.New("review packet source changed while opening")
	}
	_, err = io.Copy(w, f)
	return err
}

func VerifyReviewPacket(path string) (ReviewPacketManifest, error) {
	var manifest ReviewPacketManifest
	info, err := os.Stat(path)
	if err != nil {
		return manifest, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPacketArchive {
		return manifest, errors.New("invalid or oversized review packet")
	}
	f, err := os.Open(path)
	if err != nil {
		return manifest, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return manifest, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > maxPacketArchive {
		return manifest, errors.New("review packet changed while opening")
	}
	z, err := zip.NewReader(f, opened.Size())
	if err != nil {
		return manifest, err
	}
	if len(z.File) > maxEntries+3 {
		return manifest, errors.New("too many review packet entries")
	}
	entries := map[string]*zip.File{}
	for _, file := range z.File {
		if !file.Mode().IsRegular() || entries[file.Name] != nil {
			return manifest, fmt.Errorf("invalid or duplicate review packet member %q", file.Name)
		}
		entries[file.Name] = file
	}
	index := entries[packetManifestName]
	if index == nil {
		return manifest, errors.New("review packet has no manifest")
	}
	data, err := readPacketEntry(index, maxPacketManifest)
	if err != nil {
		return manifest, err
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, fmt.Errorf("read review packet manifest: %w", err)
	}
	if manifest.Version != 1 {
		return manifest, fmt.Errorf("unsupported review packet version %d", manifest.Version)
	}
	if !instanceName.MatchString(manifest.Name) || !component(manifest.Name) ||
		!validPacketHex(manifest.Generation, sha256.Size) ||
		!validPacketGitOID(manifest.Base) || !validPacketGitOID(manifest.Head) || len(manifest.Base) != len(manifest.Head) {
		return manifest, errors.New("invalid review packet source identity")
	}
	if len(entries) != len(manifest.Files)+1 {
		return manifest, errors.New("review packet membership differs from the manifest")
	}
	seen := map[string]bool{}
	remaining := int64(maxTransfer)
	for _, expected := range manifest.Files {
		member := entries[expected.Path]
		key := strings.ToUpper(expected.Path)
		if member == nil || seen[key] || expected.Size < 0 || expected.Size > remaining ||
			!validPacketHex(expected.SHA256, sha256.Size) {
			return manifest, fmt.Errorf("invalid review packet member %q", expected.Path)
		}
		seen[key] = true
		remaining -= expected.Size
		switch expected.Path {
		case packetPatchName:
		case packetReceiptName:
			if err := verifyPacketReceipt(member, manifest, expected); err != nil {
				return manifest, err
			}
			continue
		default:
			relative, found := strings.CutPrefix(expected.Path, packetArtifacts)
			if !found || ValidateWorkspacePath(relative) != nil {
				return manifest, fmt.Errorf("invalid review packet path %q", expected.Path)
			}
		}
		if err := verifyPacketEntry(member, expected); err != nil {
			return manifest, err
		}
	}
	if !seen[strings.ToUpper(packetPatchName)] || !seen[strings.ToUpper(packetReceiptName)] {
		return manifest, errors.New("review packet is missing its patch or export receipt")
	}
	return manifest, nil
}

func readPacketEntry(file *zip.File, limit int64) ([]byte, error) {
	if file.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("review packet member %q exceeds size limit", file.Name)
	}
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("review packet member %q exceeds size limit", file.Name)
	}
	return data, nil
}

func verifyPacketReceipt(file *zip.File, manifest ReviewPacketManifest, record ReviewPacketFile) error {
	data, err := readPacketEntry(file, 8<<20)
	if err != nil {
		return err
	}
	var saved receipt
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if int64(len(data)) != record.Size || record.SHA256 != manifest.Generation ||
		fmt.Sprintf("%x", sha256.Sum256(data)) != record.SHA256 ||
		saved.InitialHEAD != manifest.Base || saved.Head != manifest.Head {
		return errors.New("review packet export receipt differs from its source information")
	}
	return nil
}

func verifyPacketEntry(file *zip.File, expected ReviewPacketFile) error {
	if file.UncompressedSize64 != uint64(expected.Size) {
		return fmt.Errorf("review packet member %q has a different size", file.Name)
	}
	r, err := file.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	sum := sha256.New()
	size, err := io.Copy(sum, io.LimitReader(r, expected.Size+1))
	if err != nil {
		return fmt.Errorf("read review packet member %q: %w", file.Name, err)
	}
	if size != expected.Size || hex.EncodeToString(sum.Sum(nil)) != expected.SHA256 {
		return fmt.Errorf("review packet member %q differs from its manifest digest", file.Name)
	}
	return nil
}

func validPacketGitOID(value string) bool {
	return validPacketHex(value, 20) || validPacketHex(value, sha256.Size)
}

func validPacketHex(value string, size int) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == size && strings.ToLower(value) == value
}
