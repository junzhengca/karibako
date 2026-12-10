package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/kit"
	"github.com/junzhengca/karibako/internal/vm"
)

func kitCLI(args []string, out, errout io.Writer) error {
	if len(args) < 2 {
		return errors.New("usage: kit create FILE --repo CHECKOUT | kit import --sha256 DIGEST FILE")
	}
	s, err := vm.Open()
	if err != nil {
		return err
	}
	switch args[0] {
	case "create":
		o, err := parseOptions(args[2:], s.Home)
		if err != nil {
			return err
		}
		if o.repo == "" && o.configPath == "" {
			return errors.New("kit create requires --repo or --config")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		digest, err := kit.Create(s.Home, filepath.Dir(exe), args[1], o.config)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, digest)
		return err
	case "import":
		fs := flag.NewFlagSet("kit import", flag.ContinueOnError)
		fs.SetOutput(errout)
		digest := fs.String("sha256", "", "expected SHA-256 of the kit archive")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 || *digest == "" {
			return errors.New("usage: kit import --sha256 DIGEST FILE")
		}
		lock, err := s.LockPackInstall()
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := kit.Import(s.Home, fs.Arg(0), *digest); err != nil {
			return err
		}
		fmt.Fprintln(errout, unsignedNotice)
		_, err = fmt.Fprintln(out, "Kit imported")
		return err
	default:
		return errors.New("usage: kit create FILE --repo CHECKOUT | kit import --sha256 DIGEST FILE")
	}
}
