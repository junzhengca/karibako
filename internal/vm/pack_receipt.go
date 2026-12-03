package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
)

const packReceiptFilename = "pack-receipt.json"

type packReceipt struct {
	Version      int                `json:"version"`
	InstanceID   string             `json:"instance_id"`
	GuestOS      string             `json:"guest_os"`
	GuestArch    string             `json:"guest_arch"`
	PayloadState string             `json:"payload_state"`
	Packs        []packReceiptEntry `json:"packs"`
}

type packReceiptEntry struct {
	project.PackSelection
	Setup *packSetupReceipt `json:"setup,omitempty"`
}

type packSetupReceipt struct {
	State     string `json:"state"`
	Completed int    `json:"completed_commands"`
	Skipped   int    `json:"skipped_commands,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
}

func initPackReceipt(dir string, sp Spec, selections []project.PackSelection) error {
	packs := make([]packReceiptEntry, len(selections))
	for n, selection := range selections {
		if selection.Payloads == nil {
			selection.Payloads = []project.File{}
		}
		packs[n] = packReceiptEntry{PackSelection: selection}
	}
	return writeJSON(filepath.Join(dir, packReceiptFilename), packReceipt{
		Version: 1, InstanceID: sp.ID, GuestOS: sp.EffectiveGuestOS(), GuestArch: GuestArch,
		PayloadState: "pending", Packs: packs,
	})
}

func readPackReceipt(dir string, sp Spec) (packReceipt, error) {
	var receipt packReceipt
	err := readJSON(filepath.Join(dir, packReceiptFilename), &receipt)
	if errors.Is(err, os.ErrNotExist) {
		return receipt, fmt.Errorf("sandbox %s has no recorded pack receipt", sp.Name)
	}
	if err != nil {
		return receipt, err
	}
	if receipt.Version != 1 {
		return receipt, fmt.Errorf("unsupported pack receipt version %d", receipt.Version)
	}
	if receipt.InstanceID != sp.ID {
		return receipt, errors.New("pack receipt belongs to a different sandbox")
	}
	switch receipt.PayloadState {
	case "pending", "verified", "failed":
	default:
		return receipt, errors.New("invalid pack receipt payload state")
	}
	return receipt, nil
}

// RecordPackTransfer updates the receipt once the whole verified payload batch
// reaches the guest, or records that transfer failed before setup.
func (s Store) RecordPackTransfer(sp Spec, installed bool) error {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	receipt, err := readPackReceipt(dir, sp)
	if err != nil {
		return err
	}
	receipt.PayloadState = "failed"
	if installed {
		receipt.PayloadState = "verified"
	}
	return writeJSON(filepath.Join(dir, packReceiptFilename), receipt)
}

// ReadPackReceipt combines the verified plan with the same progress record
// that setup uses to resume. No second write is needed to record hook results.
func (s Store) ReadPackReceipt(sp Spec) (packReceipt, error) {
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return packReceipt{}, err
	}
	receipt, err := readPackReceipt(dir, sp)
	if err != nil {
		return receipt, err
	}
	progress, err := readSetupProgress(filepath.Join(dir, "setup.json"), sp)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return receipt, err
	}
	for i := range receipt.Packs {
		entry := &receipt.Packs[i]
		entry.Setup = &packSetupReceipt{State: "pending"}
		if entry.SetupCommands == 0 {
			entry.Setup.State = "not_required"
			continue
		}
		if err == nil {
			if entry.FirstSetup <= 0 || entry.SetupCommands < 0 {
				return receipt, errors.New("invalid pack receipt setup range")
			}
			start := entry.FirstSetup - 1
			if entry.SetupCommands > len(progress.Hooks)-start {
				return receipt, errors.New("invalid pack receipt setup range")
			}
			entry.Setup = describePackSetup(progress, start, entry.SetupCommands)
		}
	}
	return receipt, nil
}

func describePackSetup(progress setupProgress, start, count int) *packSetupReceipt {
	settled := min(count, max(0, progress.Completed-start))
	summary := &packSetupReceipt{State: "pending"}
	for _, command := range progress.Skipped {
		if command >= start && command-start < count {
			summary.Skipped++
		}
	}
	summary.Completed = settled - summary.Skipped
	switch {
	case settled == count && summary.Skipped > 0:
		summary.State = "completed_with_skips"
	case settled == count:
		summary.State = "completed"
		exit := 0
		summary.ExitCode = &exit
	case progress.Completed < start:
	case progress.Uncertain:
		summary.State = "uncertain"
	case progress.LastExitCode != nil:
		summary.State = "failed"
		summary.ExitCode = progress.LastExitCode
	}
	return summary
}
