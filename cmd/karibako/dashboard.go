//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/dashboard"
	"github.com/junzhengca/karibako/internal/vm"
	"github.com/junzhengca/karibako/internal/workspace"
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
	mux.HandleFunc("GET /api/v1/sandboxes/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		s, err := vm.Open()
		var detail sandboxDetail
		if err == nil && vm.ValidName(name) {
			detail, err = sandboxDetails(s, name)
		}
		if (err == nil && !vm.ValidName(name)) || clierr.Of(err) == clierr.UnknownInstance {
			apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, fmt.Sprintf("no sandbox named %q", name)})
			return
		}
		if err != nil {
			apiJSON(w, http.StatusInternalServerError, apiError{clierr.Of(err), err.Error()})
			return
		}
		apiJSON(w, http.StatusOK, detail)
	})
	// Exports outlive their sandbox, so this answers for destroyed names too, like exports NAME --json.
	mux.HandleFunc("GET /api/v1/sandboxes/{name}/exports", func(w http.ResponseWriter, r *http.Request) {
		s, err := vm.Open()
		rows := []workspace.ExportGeneration{}
		if err == nil && vm.ValidName(r.PathValue("name")) {
			rows, err = workspace.ListExports(s.Home, r.PathValue("name"))
		}
		if err != nil {
			apiJSON(w, http.StatusInternalServerError, apiError{clierr.Of(err), err.Error()})
			return
		}
		apiJSON(w, http.StatusOK, rows)
	})
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/start", lifecycleAction([]string{"start"}))
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/stop", lifecycleAction([]string{"stop"}))
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/export", lifecycleAction([]string{"export", "--json"}))
	// The guard needs a running guest, so the check starts the sandbox first, as destroy does.
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/destroy-check", lifecycleAction([]string{"start"}, []string{"destroy", "--check", "--json"}))
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/destroy", func(w http.ResponseWriter, r *http.Request) {
		switch r.FormValue("discard") {
		case "":
			lifecycleAction([]string{"destroy"})(w, r)
		case r.PathValue("name"):
			lifecycleAction([]string{"destroy", "--discard"})(w, r)
		default:
			apiJSON(w, http.StatusBadRequest, apiError{clierr.InvalidInput, "type the sandbox name to discard its unexported work"})
		}
	})
	dashboardForwards(mux)
	// One generation's review and verify-export result; it also answers for destroyed names.
	mux.HandleFunc("GET /api/v1/sandboxes/{name}/exports/{generation}", func(w http.ResponseWriter, r *http.Request) {
		name, generation := r.PathValue("name"), r.PathValue("generation")
		s, err := vm.Open()
		if err != nil {
			apiJSON(w, http.StatusInternalServerError, apiError{clierr.Of(err), err.Error()})
			return
		}
		review, err := exportReview(s, name, generation)
		if err != nil {
			apiJSON(w, http.StatusNotFound, apiError{clierr.InvalidInput, fmt.Sprintf("no export generation %q for %q: %v", generation, name, err)})
			return
		}
		apiJSON(w, http.StatusOK, review)
	})
	mux.HandleFunc("GET /api/v1/sandboxes/{name}/logs", dashboardLogs)
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		apiJSON(w, http.StatusNotFound, apiError{clierr.InvalidInput, "unknown API endpoint " + r.Method + " " + r.URL.Path})
	})
	return mux
}

// sandboxDetail is the inspect --json document plus what the detail page shows beside it.
// Unavailable maps a field name to why it could not be read.
type sandboxDetail struct {
	instanceInspection
	BootStage             string            `json:"boot_stage"`
	OverlayAllocatedBytes int64             `json:"overlay_allocated_bytes"`
	LatestVerifiedExport  string            `json:"latest_verified_export"`
	SSHConfig             string            `json:"ssh_config"`
	Unavailable           map[string]string `json:"unavailable,omitempty"`
}

// sandboxDetails reads saved state like inspect and browse do; it never starts or locks the sandbox.
func sandboxDetails(s vm.Store, name string) (sandboxDetail, error) {
	sp, err := s.Read(name)
	if err != nil {
		return sandboxDetail{}, err
	}
	detail := sandboxDetail{instanceInspection: inspection(s, sp), BootStage: s.BootStage(sp), Unavailable: map[string]string{}}
	if detail.OverlayAllocatedBytes, err = s.OverlayAllocatedBytes(sp); err != nil {
		detail.Unavailable["overlay_allocated_bytes"] = err.Error()
	}
	if detail.LatestVerifiedExport, err = workspace.LatestVerifiedExport(s.Home, name, sp.ID); err != nil {
		detail.Unavailable["latest_verified_export"] = err.Error()
	}
	var config strings.Builder
	if err := s.WriteSSHConfig(sp, &config); err != nil {
		detail.Unavailable["ssh_config"] = err.Error()
	}
	detail.SSHConfig = config.String()
	// A concurrent destroy and create can reuse the name while the details are read.
	if current, err := s.Read(name); err != nil {
		return sandboxDetail{}, err
	} else if current.ID != sp.ID {
		return sandboxDetail{}, clierr.With(fmt.Errorf("sandbox %s changed while it was read", name), clierr.UnknownInstance)
	}
	return detail, nil
}

// lifecycleAction runs CLI commands in process on the sandbox named in the path, so the dashboard takes the
// same locks, runs the same destroy guard, and reports the same errors as the CLI. A busy lock names its holder.
func lifecycleAction(commands ...[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !vm.ValidName(name) {
			apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, fmt.Sprintf("no sandbox named %q", name)})
			return
		}
		// A closed tab must not interrupt a half-finished stop or destroy.
		ctx := context.WithoutCancel(r.Context())
		var out bytes.Buffer
		for _, command := range commands {
			out.Reset()
			if err := cli(ctx, append([]string{command[0], name}, command[1:]...), nil, &out, io.Discard); err != nil {
				apiJSON(w, apiStatus(clierr.Of(err)), apiError{clierr.Of(err), err.Error()})
				return
			}
		}
		if out.Len() == 0 {
			apiJSON(w, http.StatusOK, map[string]string{"name": name})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out.Bytes())
	}
}

func apiStatus(code clierr.Code) int {
	switch code {
	case clierr.UnknownInstance:
		return http.StatusNotFound
	case clierr.BusyLock, clierr.DirtyDestroy:
		return http.StatusConflict
	case clierr.InvalidInput:
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// exportReviewDoc is one exports row with the verify-export result and the review output for its commits.
type exportReviewDoc struct {
	workspace.ExportGeneration
	Verified    bool   `json:"verified"`
	VerifyError string `json:"verify_error,omitempty"`
	Review      string `json:"review"`
	ReviewError string `json:"review_error,omitempty"`
}

// reviewLimit keeps one huge diff from exhausting the dashboard's memory.
const reviewLimit = 16 << 20

type reviewBuffer struct {
	strings.Builder
	full bool
}

func (b *reviewBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > reviewLimit {
		b.full = true
		return 0, errors.New("review too large")
	}
	return b.Builder.Write(p)
}

// exportReview reads only saved exports and staging refs, so destroyed sandboxes keep their history.
func exportReview(s vm.Store, name, generation string) (exportReviewDoc, error) {
	row, err := workspace.ReadExportGeneration(s.Home, name, generation)
	if err != nil {
		return exportReviewDoc{}, err
	}
	doc := exportReviewDoc{ExportGeneration: row, Verified: true}
	if err := workspace.VerifyExport(s.Home, name, generation); err != nil {
		doc.Verified, doc.VerifyError = false, err.Error()
	}
	if !row.Commits {
		return doc, nil
	}
	// Like review, fall back to the live sandbox's import for older exports, unless another instance made them.
	var legacy string
	if sp, err := s.Read(name); err == nil && (row.InstanceID == "" || sp.ID == row.InstanceID) {
		legacy = sp.InitialHEAD
	}
	var review reviewBuffer
	if err := workspace.ReviewGeneration(s.Home, name, generation, legacy, &review); err != nil {
		doc.ReviewError = err.Error()
	}
	if review.full {
		doc.ReviewError = fmt.Sprintf("the review is larger than %d MiB; run karibako review-worktree %s %s DEST to read it", reviewLimit>>20, name, generation)
	}
	doc.Review = review.String()
	return doc, nil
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
