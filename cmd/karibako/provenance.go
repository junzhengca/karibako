//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type provenanceRun struct {
	InstanceID     string `json:"instance_id"`
	Name           string `json:"name"`
	ImportedCommit string `json:"imported_commit"`
	ExitStatus     int    `json:"exit_status"`
	ElapsedMillis  int64  `json:"elapsed_ms"`
}

type buildRecord struct {
	Version          int                        `json:"version"`
	Task             string                     `json:"task"`
	SourceCommit     string                     `json:"source_commit"`
	RunReceipt       string                     `json:"run_receipt"`
	RunReceiptSHA256 string                     `json:"run_receipt_sha256"`
	Run              provenanceRun              `json:"run"`
	Export           workspace.ExportGeneration `json:"export"`
	ExportReceipt    string                     `json:"export_receipt"`
	Artifact         workspace.ArtifactFile     `json:"artifact"`
	Toolchain        json.RawMessage            `json:"toolchain"`
}

type buildRecordResult struct {
	Path   string      `json:"path"`
	Record buildRecord `json:"record"`
}

func provenance(s vm.Store, args []string, out io.Writer) error {
	switch {
	case len(args) == 5 && args[0] == "record":
		record, err := recordProvenance(s, args[1], args[2], args[3], args[4])
		if err != nil {
			return err
		}
		return printJSON(out, record)
	case len(args) == 2 && args[0] == "find":
		return findProvenance(s.Home, args[1], out)
	default:
		return errors.New("usage: provenance record TASK RUN.json GENERATION ARTIFACT_PATH | provenance find FILE")
	}
}

func recordProvenance(s vm.Store, task, path, generation, artifact string) (buildRecordResult, error) {
	result := buildRecordResult{}
	if strings.TrimSpace(task) == "" {
		return result, errors.New("build provenance requires a task name")
	}
	if err := workspace.ValidateWorkspacePath(artifact); err != nil {
		return result, fmt.Errorf("invalid artifact path %q", artifact)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return result, err
	}
	original, err := os.Open(path)
	if err != nil {
		return result, err
	}
	data, err := readRegularProvenanceFile(original, 32<<20)
	if err != nil {
		return result, err
	}
	var run provenanceRun
	if err := json.Unmarshal(data, &run); err != nil {
		return result, fmt.Errorf("read run receipt: %w", err)
	}
	if !vm.ValidName(run.Name) || run.InstanceID == "" || run.ImportedCommit == "" {
		return result, errors.New("run receipt must name a sandbox, instance ID, and imported commit")
	}
	lock, err := s.Lock(run.Name)
	if err != nil {
		return result, err
	}
	defer lock.Close()
	sp, err := s.Read(run.Name)
	if err != nil {
		return result, fmt.Errorf("read original sandbox for pack receipt: %w", err)
	}
	if sp.ID != run.InstanceID || !sp.Imported || sp.InitialHEAD != run.ImportedCommit {
		return result, errors.New("run receipt does not match the retained sandbox and its imported commit")
	}
	saved, err := workspace.ReadExportGeneration(s.Home, run.Name, generation)
	if err != nil {
		return result, err
	}
	if saved.InstanceID != run.InstanceID {
		return result, errors.New("export receipt belongs to a different sandbox instance")
	}
	files, err := workspace.ExportArtifacts(s.Home, run.Name, generation)
	if err != nil {
		return result, err
	}
	i := slices.IndexFunc(files, func(file workspace.ArtifactFile) bool { return file.Path == artifact })
	if i < 0 {
		return result, fmt.Errorf("no artifact %q in generation %s", artifact, generation)
	}
	packs, err := s.ReadPackReceipt(sp)
	if err != nil {
		return result, err
	}
	if packs.PayloadState != "verified" {
		return result, errors.New("sandbox pack receipt does not verify payload delivery")
	}
	evidence, err := json.Marshal(packs)
	if err != nil {
		return result, err
	}
	result.Record = buildRecord{
		Version: 1, Task: task, SourceCommit: run.ImportedCommit, RunReceipt: path,
		RunReceiptSHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Run: run,
		Export: saved, ExportReceipt: filepath.Join(s.Home, "exports", run.Name, generation, "receipt.json"),
		Artifact: files[i], Toolchain: evidence,
	}
	result.Path, err = saveBuildRecord(s.Home, result.Record)
	return result, err
}

func findProvenance(home, file string, out io.Writer) error {
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("provenance lookup needs a regular file")
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return errors.New("file changed while opening")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	records, err := listBuildRecords(home, digest)
	if err != nil {
		return err
	}
	return printJSON(out, struct {
		SHA256  string              `json:"sha256"`
		Records []buildRecordResult `json:"records"`
	}{SHA256: digest, Records: records})
}

const maxBuildRecordBytes = 8 << 20

func saveBuildRecord(home string, record buildRecord) (string, error) {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if len(data) > maxBuildRecordBytes {
		return "", errors.New("build provenance record exceeds 8 MiB")
	}
	root, err := openBuildRecordRoot(home, record.Artifact.SHA256, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := fmt.Sprintf("%x.json", sha256.Sum256(data))
	path := filepath.Join(root.Name(), name)
	previous, err := readStoredBuildRecord(root, name)
	if err == nil {
		if !bytes.Equal(previous, data) {
			return "", errors.New("build provenance record differs from its index digest")
		}
		return path, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	tmp := ".pending-" + tempName()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if err := root.Rename(tmp, name); err != nil {
		old, readErr := readStoredBuildRecord(root, name)
		if readErr != nil || !bytes.Equal(old, data) {
			return "", err
		}
	}
	return path, nil
}

func listBuildRecords(home, digest string) ([]buildRecordResult, error) {
	results := []buildRecordResult{}
	root, err := openBuildRecordRoot(home, digest, false)
	if errors.Is(err, os.ErrNotExist) {
		return results, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !validProvenanceDigest(id) {
			continue
		}
		data, err := readStoredBuildRecord(root, name)
		if err != nil {
			return nil, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != id {
			return nil, fmt.Errorf("build provenance record %s differs from its index digest", name)
		}
		var record buildRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, err
		}
		if record.Version != 1 {
			return nil, fmt.Errorf("unsupported build provenance format %d", record.Version)
		}
		if record.Artifact.SHA256 != digest {
			return nil, errors.New("build provenance record belongs to a different artifact digest")
		}
		results = append(results, buildRecordResult{Path: filepath.Join(root.Name(), name), Record: record})
	}
	return results, nil
}

func openBuildRecordRoot(home, digest string, create bool) (*os.Root, error) {
	if !validProvenanceDigest(digest) {
		return nil, errors.New("invalid artifact SHA-256")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	relative := filepath.Join("build-records", digest)
	for _, path := range []string{"build-records", relative} {
		if create {
			if err := root.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
		}
		info, err := root.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("invalid build provenance directory %s", path)
		}
	}
	return root.OpenRoot(relative)
}

func readStoredBuildRecord(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("build provenance record must be a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	return readRegularProvenanceFile(f, maxBuildRecordBytes)
}

func readRegularProvenanceFile(f *os.File, limit int64) ([]byte, error) {
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid or oversized provenance input")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("oversized provenance input")
	}
	return data, nil
}

func validProvenanceDigest(digest string) bool {
	raw, err := hex.DecodeString(digest)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(digest) == digest
}
