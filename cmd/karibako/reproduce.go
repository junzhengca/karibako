//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type reproductionRun struct {
	Receipt       runReceipt              `json:"receipt"`
	Export        *workspace.ExportResult `json:"export,omitempty"`
	ExportReceipt string                  `json:"export_receipt,omitempty"`
	Error         string                  `json:"error,omitempty"`
}

type reproductionArtifact struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	FirstSHA256  string `json:"first_sha256,omitempty"`
	SecondSHA256 string `json:"second_sha256,omitempty"`
}

func reproduce(ctx context.Context, s vm.Store, args []string, out, errout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: reproduce ORIGINAL.json --repo CHECKOUT --lock FILE --artifact PATH")
	}
	var paths []string
	plan, err := prepareReplay(s, args, func(fs *flag.FlagSet) {
		fs.Func("artifact", "relative output path, repeat to compare multiple files", func(path string) error {
			if err := workspace.ValidateWorkspacePath(path); err != nil {
				return fmt.Errorf("invalid artifact path %q", path)
			}
			if !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("reproduce requires at least one --artifact PATH")
	}
	if plan.receiptPath != "" {
		return errors.New("reproduce reports both receipts on standard output")
	}

	report := struct {
		Reproducible bool                   `json:"reproducible"`
		Runs         [2]reproductionRun     `json:"runs"`
		Artifacts    []reproductionArtifact `json:"artifacts"`
	}{Reproducible: true}
	var inventories [2][]workspace.ArtifactFile
	for i := range report.Runs {
		if err := ctx.Err(); err != nil {
			report.Runs[i].Error = err.Error()
		} else {
			report.Runs[i], inventories[i] = reproduceRun(ctx, s, plan, errout)
		}
		if report.Runs[i].Error != "" {
			report.Reproducible = false
		}
	}
	report.Artifacts = compareReproductionArtifacts(paths, inventories[0], inventories[1])
	for _, artifact := range report.Artifacts {
		if artifact.Status != "same" {
			report.Reproducible = false
		}
	}
	if err := printJSON(out, report); err != nil {
		return err
	}
	if !report.Reproducible {
		return errors.New("build reproduction did not produce matching successful runs and artifacts")
	}
	return nil
}

func reproduceRun(ctx context.Context, s vm.Store, plan replayPlan, progress io.Writer) (reproductionRun, []workspace.ArtifactFile) {
	receipt, err := runFreshSandbox(ctx, s, plan.opts, plan.metadata.Argv, "", plan.metadata, nil, progress, progress)
	result := reproductionRun{Receipt: receipt}
	var artifacts []workspace.ArtifactFile
	if receipt.InstanceID != "" {
		export, files, exportErr := saveReproductionArtifacts(ctx, s, receipt)
		if export.Generation != "" {
			result.Export = &export
			result.ExportReceipt = filepath.Join(export.Directory, "receipt.json")
		}
		artifacts = files
		err = errors.Join(err, exportErr)
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result, artifacts
}

func saveReproductionArtifacts(ctx context.Context, s vm.Store, receipt runReceipt) (result workspace.ExportResult, files []workspace.ArtifactFile, err error) {
	lock, err := s.Lock(receipt.Name)
	if err != nil {
		return result, nil, err
	}
	defer lock.Close()
	sp, err := s.Read(receipt.Name)
	if err != nil {
		return result, nil, err
	}
	if sp.ID != receipt.InstanceID {
		return result, nil, errors.New("sandbox identity changed before export")
	}
	defer func() {
		err = errors.Join(err, halt(context.Background(), s, sp, false))
	}()
	if !sp.Imported || sp.InitialHEAD != receipt.ImportedCommit {
		return result, nil, errors.New("sandbox did not import the recorded input")
	}
	quota, err := project.ArtifactQuota(s.Home, sp.ArtifactsMiB)
	if err != nil {
		return result, nil, err
	}
	result, err = workspace.PublishExportForInstance(remote(ctx, s, sp), s.Home, sp.Name, sp.ID, false, true, sp.EffectiveGuestOS(), sp.InitialHEAD, quota)
	if err != nil {
		return result, nil, err
	}
	files, err = workspace.ExportArtifacts(s.Home, sp.Name, result.Generation)
	return result, files, err
}

func compareReproductionArtifacts(paths []string, first, second []workspace.ArtifactFile) []reproductionArtifact {
	firstDigests, secondDigests := map[string]string{}, map[string]string{}
	for _, artifact := range first {
		firstDigests[artifact.Path] = artifact.SHA256
	}
	for _, artifact := range second {
		secondDigests[artifact.Path] = artifact.SHA256
	}
	result := make([]reproductionArtifact, 0, len(paths))
	for _, path := range paths {
		a := reproductionArtifact{Path: path, FirstSHA256: firstDigests[path], SecondSHA256: secondDigests[path]}
		switch {
		case first == nil || second == nil:
			a.Status = "unavailable"
		case a.FirstSHA256 == "" && a.SecondSHA256 == "":
			a.Status = "missing_both"
		case a.FirstSHA256 == "":
			a.Status = "missing_first"
		case a.SecondSHA256 == "":
			a.Status = "missing_second"
		case a.FirstSHA256 != a.SecondSHA256:
			a.Status = "changed"
		default:
			a.Status = "same"
		}
		result = append(result, a)
	}
	return result
}
