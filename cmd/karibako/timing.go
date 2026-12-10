//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/task"
	"github.com/junzhengca/karibako/internal/vm"
	"golang.org/x/crypto/ssh"
)

type timingResources struct {
	Host        string `json:"host"`
	Guest       string `json:"guest"`
	Accelerator string `json:"accelerator"`
	Firmware    string `json:"firmware"`
	GuestInit   string `json:"guest_init,omitempty"`
	CPUs        int    `json:"vcpus"`
	MemoryMiB   int    `json:"memory_mib"`
	DiskGiB     int    `json:"disk_gib"`
}

type taskTimingReceipt struct {
	Version        int             `json:"version"`
	RunID          string          `json:"run_id"`
	InstanceID     string          `json:"instance_id"`
	Name           string          `json:"name"`
	Task           string          `json:"task"`
	ImportedCommit string          `json:"imported_commit,omitempty"`
	Profile        string          `json:"profile_sha256"`
	Resources      timingResources `json:"resources"`
	ElapsedMillis  int64           `json:"elapsed_ms"`
	ExitStatus     int             `json:"exit_status"`
}

func runTimedTask(ctx context.Context, s vm.Store, sp vm.Spec, args []string, path string, in io.Reader, out, errout io.Writer) error {
	order, err := task.Order(sp.Tasks, sp.TaskNeeds, []string{args[0]})
	if err != nil {
		return err
	}
	commands := make([][]string, 0, len(order))
	for _, name := range order {
		commands = append(commands, sp.Tasks[name])
	}
	profile, err := json.Marshal(struct {
		Commands [][]string
		Args     []string
		Services []project.Service
	}{commands, args[1:], sp.Services})
	if err != nil {
		return err
	}
	var runID [16]byte
	rand.Read(runID[:])
	receipt := taskTimingReceipt{
		Version: 1, RunID: hex.EncodeToString(runID[:]), InstanceID: sp.ID, Name: sp.Name,
		Task: args[0], ImportedCommit: sp.InitialHEAD, Profile: fmt.Sprintf("%x", sha256.Sum256(profile)),
		Resources: timingResources{
			Host: vm.Host, Guest: sp.EffectiveGuestOS() + "/" + vm.GuestArch, Accelerator: vm.Accelerator,
			Firmware: sp.EffectiveFirmware(), GuestInit: sp.GuestInit, CPUs: sp.CPUs, MemoryMiB: sp.MemoryMiB, DiskGiB: sp.DiskGiB,
		},
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("open task timing receipt: %w", err)
	}

	start := time.Now()
	runErr := s.RunTask(ctx, sp, args[0], args[1:], in, out, errout)
	receipt.ElapsedMillis = time.Since(start).Milliseconds()
	if runErr != nil {
		var timeout *task.TimeoutError
		var guestExit *ssh.ExitError
		switch {
		case errors.As(runErr, &timeout):
			receipt.ExitStatus = task.TimeoutExitCode
		case errors.As(runErr, &guestExit) && guestExit.ExitStatus() >= 0 && guestExit.ExitStatus() <= 255:
			receipt.ExitStatus = guestExit.ExitStatus()
		default:
			receipt.ExitStatus = 125
		}
	}
	if err := errors.Join(jsonOut(file, receipt), file.Close()); err != nil {
		_ = os.Remove(path)
		err = fmt.Errorf("write task timing receipt: %w", err)
		if runErr == nil {
			return err
		}
		fmt.Fprintln(errout, "karibako:", err)
	}
	return runErr
}

type timingSample struct {
	taskTimingReceipt
	path string
}

type timingSummary struct {
	Samples        int             `json:"samples"`
	Resources      timingResources `json:"resources"`
	ImportedCommit string          `json:"imported_commit,omitempty"`
	MedianMS       *float64        `json:"median_ms,omitempty"`
}

type timingMismatch struct {
	Receipt   string          `json:"receipt"`
	Reason    string          `json:"reason"`
	Resources timingResources `json:"resources"`
}

func compareTaskTimings(args []string, out io.Writer) error {
	var beforePaths, afterPaths []string
	fs := flag.NewFlagSet("compare-timings", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("before", "baseline task receipt", func(path string) error {
		beforePaths = append(beforePaths, path)
		return nil
	})
	fs.Func("after", "candidate task receipt", func(path string) error {
		afterPaths = append(afterPaths, path)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || len(beforePaths) == 0 || len(afterPaths) == 0 {
		return errors.New("compare-timings needs at least one --before and one --after task receipt")
	}
	seen := map[string]bool{}
	before, err := readTimingSamples(beforePaths, seen)
	if err != nil {
		return err
	}
	after, err := readTimingSamples(afterPaths, seen)
	if err != nil {
		return err
	}
	baseline := before[0]
	result := struct {
		Task       string           `json:"task"`
		Comparable bool             `json:"comparable"`
		Before     timingSummary    `json:"before"`
		After      timingSummary    `json:"after"`
		DeltaMS    *float64         `json:"delta_ms,omitempty"`
		Mismatches []timingMismatch `json:"mismatches,omitempty"`
	}{
		Task:   baseline.Task,
		Before: timingSummary{Samples: len(before), Resources: baseline.Resources, ImportedCommit: baseline.ImportedCommit},
		After:  timingSummary{Samples: len(after), Resources: after[0].Resources, ImportedCommit: after[0].ImportedCommit},
	}
	for _, set := range [][]timingSample{before, after} {
		for _, sample := range set {
			var mismatch string
			switch {
			case sample.Resources != baseline.Resources:
				mismatch = "host or guest resources differ from the baseline"
			case sample.Task != baseline.Task || sample.Profile != baseline.Profile:
				mismatch = "task or input profile differs from the baseline"
			case sample.ImportedCommit != set[0].ImportedCommit:
				mismatch = "a single run set contains different imported commits"
			}
			if mismatch != "" {
				result.Mismatches = append(result.Mismatches, timingMismatch{sample.path, mismatch, sample.Resources})
			}
		}
	}
	result.Comparable = len(result.Mismatches) == 0
	if result.Comparable {
		left, right := timingMedian(before), timingMedian(after)
		delta := right - left
		result.Before.MedianMS, result.After.MedianMS, result.DeltaMS = &left, &right, &delta
	}
	if err := printJSON(out, result); err != nil {
		return err
	}
	if !result.Comparable {
		return errors.New("task timing receipts have mismatched inputs or resources")
	}
	return nil
}

func readTimingSamples(paths []string, seen map[string]bool) ([]timingSample, error) {
	samples := make([]timingSample, 0, len(paths))
	for _, path := range paths {
		receipt, err := readTaskTiming(path)
		if err != nil {
			return nil, fmt.Errorf("read task timing receipt %s: %w", path, err)
		}
		if seen[receipt.RunID] {
			return nil, fmt.Errorf("task timing receipt %s repeats a run", path)
		}
		seen[receipt.RunID] = true
		samples = append(samples, timingSample{taskTimingReceipt: receipt, path: path})
	}
	return samples, nil
}

func readTaskTiming(path string) (taskTimingReceipt, error) {
	var receipt taskTimingReceipt
	f, err := os.Open(path)
	if err != nil {
		return receipt, err
	}
	defer f.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return receipt, err
	}
	if len(data) > limit {
		return receipt, errors.New("task timing receipt exceeds 1 MiB")
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return receipt, err
	}
	resources := receipt.Resources
	id, idErr := hex.DecodeString(receipt.RunID)
	profile, profileErr := hex.DecodeString(receipt.Profile)
	if receipt.Version != 1 || idErr != nil || len(id) != 16 || profileErr != nil || len(profile) != sha256.Size ||
		receipt.Task == "" || receipt.ElapsedMillis < 0 || resources.Host == "" || resources.Guest == "" ||
		resources.Accelerator == "" || resources.Firmware == "" || resources.CPUs <= 0 || resources.MemoryMiB <= 0 || resources.DiskGiB <= 0 {
		return receipt, errors.New("invalid or unsupported task timing receipt")
	}
	if receipt.ExitStatus != 0 {
		return receipt, errors.New("task timing comparison requires successful runs")
	}
	return receipt, nil
}

func timingMedian(samples []timingSample) float64 {
	values := make([]int64, 0, len(samples))
	for _, sample := range samples {
		values = append(values, sample.ElapsedMillis)
	}
	slices.Sort(values)
	mid := len(values) / 2
	if len(values)%2 != 0 {
		return float64(values[mid])
	}
	return (float64(values[mid-1]) + float64(values[mid])) / 2
}
