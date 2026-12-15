//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

type runReplayMetadata struct {
	ReplayVersion int             `json:"replay_version,omitempty"`
	Argv          []string        `json:"argv,omitempty"`
	LockSHA256    string          `json:"lock_sha256,omitempty"`
	ReplayOf      *runReceiptLink `json:"replay_of,omitempty"`
}

type runReceiptLink struct {
	InstanceID    string `json:"instance_id"`
	ReceiptSHA256 string `json:"receipt_sha256"`
}

type replayPlan struct {
	opts        options
	receiptPath string
	metadata    runReplayMetadata
}

func replay(ctx context.Context, s vm.Store, args []string, in io.Reader, out, errout io.Writer) error {
	plan, err := prepareReplay(s, args)
	if err != nil {
		return err
	}
	if plan.receiptPath == "" {
		return errors.New("replay requires --receipt FILE for the new run")
	}
	_, err = runFreshSandbox(ctx, s, plan.opts, plan.metadata.Argv, plan.receiptPath, plan.metadata, in, out, errout)
	if err != nil {
		return fmt.Errorf("replay of sandbox %s: %w", plan.metadata.ReplayOf.InstanceID, err)
	}
	return nil
}

func prepareReplay(s vm.Store, args []string, registerFlags ...func(*flag.FlagSet)) (replayPlan, error) {
	var plan replayPlan
	if len(args) == 0 {
		return plan, errors.New("usage: replay ORIGINAL.json --repo CHECKOUT --lock FILE --receipt FILE")
	}
	original, digest, err := readReplayReceipt(args[0])
	if err != nil {
		return plan, err
	}
	var locks projectLockFlags
	registerFlags = append(registerFlags, locks.register)
	o, err := parseSandboxOptionsWithPolicy(args[1:], s.Home, nil, &plan.receiptPath, nil, true, registerFlags...)
	if err != nil {
		return plan, fmt.Errorf("replay inputs for sandbox %s: %w", original.InstanceID, err)
	}
	if err := checkOptionsPolicy(s.Home, o); err != nil {
		return plan, err
	}
	if locks.match == "" || locks.write != "" || o.repo == "" {
		return plan, errors.New("replay requires --repo CHECKOUT and --lock FILE")
	}
	saved, err := readProjectLock(locks.match)
	if err != nil {
		return plan, err
	}
	lockSHA256, err := lockDigest(saved)
	if err != nil {
		return plan, err
	}
	if lockSHA256 != original.LockSHA256 || saved.Commit != original.ImportedCommit {
		return plan, errors.New("project lock does not match the original run receipt")
	}
	if o.ref != "HEAD" && o.ref != saved.Commit {
		return plan, errors.New("replay uses the recorded commit and cannot select another ref")
	}
	if err := o.config.CheckPackCompatibility(); err != nil {
		return plan, err
	}
	if err := workspace.CheckRecordedCommit(o.repo, saved.Commit); err != nil {
		return plan, fmt.Errorf("replay inputs for sandbox %s: %w", original.InstanceID, err)
	}
	o.ref = saved.Commit
	active, err := resolveProjectLock(o)
	if err != nil {
		return plan, err
	}
	if err := saved.check(active); err != nil {
		return plan, err
	}
	plan.opts = o
	plan.metadata = runReplayMetadata{
		Argv: original.Argv, LockSHA256: lockSHA256,
		ReplayOf: &runReceiptLink{InstanceID: original.InstanceID, ReceiptSHA256: digest},
	}
	return plan, nil
}

func readReplayReceipt(path string) (runReceipt, string, error) {
	var receipt runReceipt
	f, err := os.Open(path)
	if err != nil {
		return receipt, "", fmt.Errorf("open original run receipt: %w", err)
	}
	defer f.Close()
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return receipt, "", err
	}
	if len(data) > limit {
		return receipt, "", errors.New("original run receipt exceeds 32 MiB")
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return receipt, "", fmt.Errorf("read original run receipt: %w", err)
	}
	lock, err := hex.DecodeString(receipt.LockSHA256)
	if err != nil || len(lock) != sha256.Size || len(receipt.Argv) == 0 || receipt.Argv[0] == "" {
		return receipt, "", errors.New("original receipt has no recorded locked command")
	}
	if receipt.ReplayVersion != 1 {
		return receipt, "", fmt.Errorf("unsupported run replay format %d", receipt.ReplayVersion)
	}
	id, err := hex.DecodeString(receipt.InstanceID)
	if err != nil || len(id) != 16 || slices.ContainsFunc(receipt.Argv, func(arg string) bool { return strings.ContainsRune(arg, 0) }) {
		return receipt, "", errors.New("invalid original run receipt")
	}
	return receipt, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
