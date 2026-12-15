//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"fmt"
	"net/http"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
)

// dashboardForwards serves the managed forwards of forward NAME --list, --project LABEL, and --stop HANDLE.
// Like the CLI, each request holds the sandbox's session lock so a destroy cannot run underneath it.
func dashboardForwards(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/sandboxes/{name}/forwards", forwardHandler(func(w http.ResponseWriter, r *http.Request, s vm.Store, sp vm.Spec) error {
		forwards, err := s.ListManagedForwards(sp)
		if err == nil {
			apiJSON(w, http.StatusOK, forwards)
		}
		return err
	}))
	mux.HandleFunc("POST /api/v1/sandboxes/{name}/forwards/project/{label}", forwardHandler(func(w http.ResponseWriter, r *http.Request, s vm.Store, sp vm.Spec) error {
		label := r.PathValue("label")
		port, ok := sp.Forwards[label]
		if !ok {
			apiJSON(w, http.StatusNotFound, apiError{clierr.InvalidInput, fmt.Sprintf("sandbox %s has no project forward %q", sp.Name, label)})
			return nil
		}
		forward, err := s.OpenManagedForward(sp, label, 0, port)
		if err == nil {
			apiJSON(w, http.StatusCreated, forward)
		}
		return err
	}))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{name}/forwards/{id}", forwardHandler(func(w http.ResponseWriter, r *http.Request, s vm.Store, sp vm.Spec) error {
		err := s.StopManagedForward(sp, r.PathValue("id"))
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
		}
		return err
	}))
}

func forwardHandler(serve func(http.ResponseWriter, *http.Request, vm.Store, vm.Spec) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		err := clierr.With(fmt.Errorf("no sandbox named %q", name), clierr.UnknownInstance)
		var s vm.Store
		if vm.ValidName(name) {
			s, err = vm.Open()
		}
		if err == nil {
			var release func()
			if release, err = s.SessionOperation(name, "forward"); err == nil {
				defer release()
				var sp vm.Spec
				if sp, err = s.Read(name); err == nil {
					err = serve(w, r, s, sp)
				}
			}
		}
		switch {
		case err == nil:
		case clierr.Of(err) == clierr.UnknownInstance:
			apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, fmt.Sprintf("no sandbox named %q", name)})
		default:
			// A stopped sandbox, a busy port, or a duplicate label: the request was valid but the sandbox's state refused it.
			apiJSON(w, http.StatusConflict, apiError{clierr.Of(err), err.Error()})
		}
	}
}
