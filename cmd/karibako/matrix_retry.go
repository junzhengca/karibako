//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type matrixInputs struct {
	Args         []string `json:"args"`
	ConfigPath   string   `json:"config_path,omitempty"`
	ConfigDigest string   `json:"config_sha256"`
}

type matrixRetry struct {
	runReceipt
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func (cell matrixCell) passed() bool {
	if n := len(cell.Retries); n > 0 {
		return cell.Retries[n-1].State == "passed"
	}
	return cell.State == "passed"
}

func matrixConfigDigest(o options) (string, error) {
	config, err := json.Marshal(o.config)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(config)), nil
}

func retryMatrix(ctx context.Context, s vm.Store, path string, out, errout io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var result matrixManifest
	if err := json.Unmarshal(data, &result); err != nil {
		return fmt.Errorf("read matrix manifest: %w", err)
	}
	if result.Version != 1 || len(result.Cells) == 0 {
		return errors.New("unsupported or empty matrix manifest")
	}
	if !slices.ContainsFunc(result.Cells, func(cell matrixCell) bool { return !cell.passed() }) {
		return writeMatrixManifest(out, result)
	}
	if result.Inputs == nil || result.Repo == "" || result.Inputs.ConfigDigest == "" {
		return errors.New("matrix manifest is missing recorded retry inputs")
	}
	flags := matrixOptions{recorded: &result}
	o, err := parseSandboxOptionsWithPolicy(result.Inputs.Args, s.Home, nil, nil, &flags, true)
	if err != nil {
		return fmt.Errorf("reload recorded matrix inputs: %w", err)
	}
	if err := checkMatrixOptions(o, flags); err != nil {
		return err
	}
	if err := checkOptionsPolicy(s.Home, o); err != nil {
		return err
	}
	digest, err := matrixConfigDigest(o)
	if err != nil {
		return err
	}
	if digest != result.Inputs.ConfigDigest {
		return errors.New("recorded matrix project inputs changed; restore the original configuration before retrying")
	}

	var indices []int
	var attempts []matrixCell
	commits := make(map[string]error)
	for i, cell := range result.Cells {
		if cell.passed() {
			continue
		}
		if !slices.Contains(flags.refs, cell.Ref) || !slices.Contains(flags.tasks, cell.Task) ||
			(cell.ImportedCommit != "" && cell.ImportedCommit != cell.Commit) {
			return fmt.Errorf("matrix cell %d does not match its recorded input", i+1)
		}
		attempt := matrixCell{
			runReceipt:  runReceipt{Name: tempName(), ExitStatus: 125},
			matrixShard: cell.matrixShard,
			Ref:         cell.Ref, Commit: cell.Commit, Task: cell.Task,
		}
		commitErr, checked := commits[cell.Commit]
		if !checked {
			commitErr = workspace.CheckRecordedCommit(o.repo, cell.Commit)
			commits[cell.Commit] = commitErr
		}
		if commitErr != nil {
			attempt.State, attempt.Error = "setup_failed", commitErr.Error()
		}
		indices = append(indices, i)
		attempts = append(attempts, attempt)
	}

	runMatrixCells(ctx, s, o, attempts, flags, errout)
	for i, attempt := range attempts {
		cell := &result.Cells[indices[i]]
		cell.Retries = append(cell.Retries, matrixRetry{runReceipt: attempt.runReceipt, State: attempt.State, Error: attempt.Error})
	}
	return writeMatrixManifest(out, result)
}
