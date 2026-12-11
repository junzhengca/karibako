package main

import (
	"errors"
	"flag"
	"io"

	"github.com/junzhengca/karibako/internal/project"
	"github.com/junzhengca/karibako/internal/vm"
)

func serviceCLI(s vm.Store, args []string, out, errout io.Writer) error {
	if len(args) == 3 && args[0] == "revoke" {
		return s.RevokeService(args[1], args[2])
	}
	if len(args) > 0 && args[0] == "usage" {
		if len(args) > 2 {
			return errors.New("usage: service usage [NAME]")
		}
		var name string
		if len(args) == 2 {
			name = args[1]
		}
		report, err := s.ServiceUsage(name)
		if err != nil {
			return err
		}
		return printJSON(out, report)
	}
	const usage = "usage: service grant NAME --repo CHECKOUT [--endpoint URL] [--approve DIGEST] [--replace]"
	if len(args) < 2 || args[0] != "grant" {
		return errors.New(usage + "\n       service revoke INSTANCE_ID BINDING\n       service usage [NAME]")
	}
	o := project.GrantOptions{Name: args[1]}
	fs := flag.NewFlagSet("service grant", flag.ContinueOnError)
	fs.SetOutput(errout)
	fs.StringVar(&o.Repo, "repo", "", "project checkout")
	fs.StringVar(&o.Config, "config", "", "project manifest")
	fs.StringVar(&o.Endpoint, "endpoint", "", "fixed HTTP service endpoint")
	fs.StringVar(&o.SSHHost, "ssh-host", "", "host-owned SSH alias for an iOS simulator")
	fs.StringVar(&o.SimulatorTemplate, "simulator-template", "", "host-owned iOS simulator template UUID")
	fs.StringVar(&o.ExpiresAt, "expires-at", "", "grant expiry in UTC RFC3339 format")
	fs.IntVar(&o.RequestLimit, "request-limit", 0, "calls allowed per sandbox in each window")
	fs.StringVar(&o.RequestWindow, "request-window", "", "duration of each request budget window")
	fs.BoolVar(&o.AllowLinkLocal, "allow-link-local", false, "permit a link-local, cloud metadata or unspecified endpoint address")
	approval := fs.String("approve", "", "approval digest from a previous review")
	replace := fs.Bool("replace", false, "resolve a reviewed conflicting grant")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(usage)
	}
	if *approval != "" {
		review, err := s.ApproveGrant(o, *approval, *replace)
		if err != nil {
			return err
		}
		return printJSON(out, review)
	}
	edit, err := project.ReviewGrant(s.Home, o)
	if err != nil {
		return err
	}
	return printJSON(out, edit.Review)
}
