//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/dashboard"
	"github.com/junzhengca/karibako/internal/vm"
)

const dashboardUsage = "usage: dashboard [--port PORT] [--no-open] [--host ADDRESS] [--unsafe-allow-remote]"

// dashboardCLI serves the dashboard until ctx ends. It holds no sandbox lock and, like list, writes nothing but a missing data home.
func dashboardCLI(ctx context.Context, args []string, out, errout io.Writer) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	host := fs.String("host", "127.0.0.1", "listen address")
	port := fs.Int("port", 0, "listen port")
	noOpen := fs.Bool("no-open", false, "do not open a browser")
	allowRemote := fs.Bool("unsafe-allow-remote", false, "allow an address that is not loopback")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New(dashboardUsage)
	}
	ln, err := dashboard.Listen(*host, *port, *allowRemote)
	if err != nil {
		return clierr.With(err, clierr.InvalidInput)
	}
	auth := dashboard.NewAuth(ln.Addr())
	url := auth.LaunchURL()
	fmt.Fprintln(out, url)
	if !*noOpen {
		if err := dashboard.OpenBrowser(url); err != nil {
			fmt.Fprintln(errout, "karibako: could not open a browser:", err)
		}
	}
	fmt.Fprintln(errout, "Serving the dashboard. Press Ctrl-C to stop.")
	return dashboard.Serve(ctx, ln, auth.Wrap(dashboard.Handler(dashboardAPI())))
}

// dashboardAPI serves /api/v1/ with the same versioned documents as --json.
func dashboardAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/version", func(w http.ResponseWriter, r *http.Request) {
		apiJSON(w, http.StatusOK, currentBuildInfo())
	})
	mux.HandleFunc("GET /api/v1/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		s, err := vm.Open()
		var rows []listRow
		if err == nil {
			rows, err = listRows(s, "", nil, "")
		}
		if err != nil {
			apiJSON(w, http.StatusInternalServerError, apiError{clierr.Of(err), err.Error()})
			return
		}
		apiJSON(w, http.StatusOK, rows)
	})
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		apiJSON(w, http.StatusNotFound, apiError{clierr.InvalidInput, "unknown API endpoint " + r.Method + " " + r.URL.Path})
	})
	return mux
}

type apiError struct {
	Code    clierr.Code `json:"code"`
	Message string      `json:"message"`
}

func apiJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = printJSON(w, value)
}
