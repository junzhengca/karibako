package vm

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"github.com/junzhengca/karibako/internal/project"
)

// ApproveGrant re-resolves the request under the host grant lock and binds
// approval to that exact request and any existing conflicting grant.
func (s Store) ApproveGrant(opts project.GrantOptions, approval string, replace bool) (project.GrantReview, error) {
	lock, err := acquire(filepath.Join(s.Home, "locks", ".host-grants.lock"))
	if err != nil {
		return project.GrantReview{}, err
	}
	defer lock.Close()
	edit, err := project.ReviewGrant(s.Home, opts)
	if err != nil {
		return project.GrantReview{}, err
	}
	if edit.Review.Approval != approval {
		return project.GrantReview{}, errors.New("grant review changed; review the request again")
	}
	if edit.Review.Action == "replace" && !replace {
		return project.GrantReview{}, errors.New("conflicting host grant; use --replace with the reviewed approval to resolve it")
	}
	if edit.After != nil {
		current, err := os.ReadFile(edit.Review.HostConfig)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return project.GrantReview{}, err
		}
		if !bytes.Equal(current, edit.Before) {
			return project.GrantReview{}, errors.New("host configuration changed; review the request again")
		}
		if err := writeAtomic(edit.Review.HostConfig, edit.After); err != nil {
			return project.GrantReview{}, err
		}
	}
	return edit.Review, nil
}
