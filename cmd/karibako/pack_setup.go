package main

import (
	"context"
	"io"

	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
)

func resumePackSetup(ctx context.Context, s vm.Store, sp vm.Spec, choice string, before func() error, out, errout io.Writer) error {
	run := func(argv []string) error {
		return s.Run(ctx, sp, argv, nil, out, errout)
	}
	free := func() (int64, error) {
		return workspace.GuestPackFreeBytes(remote(ctx, s, sp), sp.EffectiveGuestOS())
	}
	return s.ResumeSetup(sp, choice, before, run, free)
}
