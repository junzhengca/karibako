package project

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type GrantOptions struct {
	Repo, Config, Name, Endpoint, SSHHost, SimulatorTemplate, ExpiresAt string
	RequestLimit                                                        int
	RequestWindow                                                       string
	AllowLinkLocal                                                      bool
}

type GrantReview struct {
	Repo              string         `json:"repo"`
	Operation         string         `json:"operation"`
	Service           string         `json:"service"`
	Endpoint          string         `json:"endpoint"`
	Methods           []string       `json:"methods"`
	GuestPort         int            `json:"guest_port"`
	Image             string         `json:"image,omitempty"`
	Runtime           string         `json:"runtime,omitempty"`
	Device            string         `json:"device_type,omitempty"`
	SimulatorTemplate string         `json:"simulator_template,omitempty"`
	ExpiresAt         string         `json:"expires_at,omitempty"`
	HostConfig        string         `json:"host_config"`
	Action            string         `json:"action"`
	Approval          string         `json:"approval,omitempty"`
	RequestBudget     *RequestBudget `json:"request_budget,omitempty"`
	AllowLinkLocal    bool           `json:"allow_link_local,omitempty"`
}

type GrantEdit struct {
	Review GrantReview
	Before []byte
	After  []byte
}

func ReviewGrant(home string, o GrantOptions) (GrantEdit, error) {
	var edit GrantEdit
	if o.Repo == "" {
		return edit, errors.New("grant review requires --repo")
	}
	repo, err := canonicalGrantPath(o.Repo)
	if err != nil {
		return edit, err
	}
	hostDir, err := canonicalGrantPath(home)
	if err != nil {
		return edit, err
	}
	if rel, err := filepath.Rel(repo, hostDir); err == nil && filepath.IsLocal(rel) {
		return edit, errors.New("host grants must be stored outside the checkout")
	}
	source := o.Config
	if source == "" {
		source = filepath.Join(repo, "karibako.toml")
	}
	var project manifest
	if err := readManifest(filepath.Dir(source), filepath.Base(source), "", &project); err != nil {
		return edit, fmt.Errorf("read project request: %w", err)
	}
	request, err := findGrantRequest(project.Services, o.Name)
	if err != nil {
		return edit, err
	}
	desired := grant{Service: request, Repo: repo, HostEndpoint: o.Endpoint, SSHHost: o.SSHHost, TemplateID: o.SimulatorTemplate, Expiry: o.ExpiresAt, RequestLimit: o.RequestLimit, RequestWindow: o.RequestWindow, LinkLocal: o.AllowLinkLocal}
	if err := bindService(&request, desired); err != nil {
		return edit, err
	}
	if !request.ExpiresAt.IsZero() {
		desired.Expiry = request.ExpiresAt.Format(time.RFC3339Nano)
	}
	path := filepath.Join(hostDir, "config.toml")
	root, err := os.OpenRoot(hostDir)
	if err != nil {
		return edit, err
	}
	defer root.Close()
	var config hostGrants
	original, err := readManifestDataAt(root, "config.toml")
	switch {
	case err == nil:
		if err := decodeManifest("config.toml", original, "", &config); err != nil {
			return edit, err
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return edit, err
	}
	index, err := findExistingGrant(config.Grants, repo, o.Name)
	if err != nil {
		return edit, err
	}
	action := "create"
	var previous *grant
	if index >= 0 {
		current := config.Grants[index]
		previous = &current
		action = "replace"
		if equalGrant(current, desired) {
			action = "unchanged"
		}
	}
	endpoint := request.Endpoint
	if endpoint == "" {
		endpoint = "local " + request.Kind
	}
	methods := slices.Clone(request.Methods)
	if methods == nil {
		methods = []string{}
	}
	review := GrantReview{
		Repo: repo, Operation: request.Kind, Service: o.Name, Endpoint: endpoint,
		Methods: methods, GuestPort: request.Port, Image: request.Image, Runtime: request.Runtime,
		Device: request.Device, SimulatorTemplate: request.Template, ExpiresAt: desired.Expiry, HostConfig: path, Action: action, RequestBudget: request.RequestBudget,
		AllowLinkLocal: request.AllowLinkLocal,
	}
	signature, err := json.Marshal(struct {
		Review   GrantReview
		Previous *grant
	}{review, previous})
	if err != nil {
		return edit, err
	}
	review.Approval = fmt.Sprintf("%x", sha256.Sum256(signature))
	var updated []byte
	if action != "unchanged" {
		updated, err = updateGrantConfig(original, index, desired)
		if err != nil {
			return edit, err
		}
		expected := config.Grants
		if index < 0 {
			expected = append(expected, desired)
		} else {
			expected[index] = desired
		}
		var check hostGrants
		if err := decodeManifest("config.toml", updated, "", &check); err != nil {
			return edit, err
		}
		if !slices.EqualFunc(check.Grants, expected, equalGrant) {
			return edit, errors.New("grant edit would change unrelated host configuration")
		}
	}
	return GrantEdit{Review: review, Before: original, After: updated}, nil
}

func canonicalGrantPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func findGrantRequest(requests []Service, name string) (Service, error) {
	var found Service
	names, ports := make(map[string]bool), make(map[int]bool)
	for _, r := range requests {
		if !serviceName.MatchString(r.Name) || r.Port < 1024 || r.Port > 65535 || names[r.Name] || ports[r.Port] {
			return Service{}, fmt.Errorf("invalid or conflicting guest service %q on port %d", r.Name, r.Port)
		}
		names[r.Name], ports[r.Port] = true, true
		if r.Name == name {
			found = r
		}
	}
	if found.Name == "" {
		return Service{}, fmt.Errorf("no requested service %q in the project manifest", name)
	}
	return found, nil
}

func findExistingGrant(grants []grant, repo, name string) (int, error) {
	checkout, err := os.Stat(repo)
	if err != nil {
		return -1, err
	}
	if !checkout.IsDir() {
		return -1, errors.New("grant checkout must be a directory")
	}
	index := -1
	for i, g := range grants {
		if !filepath.IsAbs(g.Repo) {
			return -1, errors.New("host grant repo must be an absolute canonical path")
		}
		info, err := os.Stat(g.Repo)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return -1, fmt.Errorf("resolve host grant checkout %s: %w", g.Repo, err)
		}
		if g.Name != name || err != nil || !os.SameFile(checkout, info) {
			continue
		}
		if index >= 0 {
			return -1, fmt.Errorf("duplicate grant for %q", name)
		}
		index = i
	}
	return index, nil
}

func equalGrant(a, b grant) bool {
	return a.Repo == b.Repo && a.HostEndpoint == b.HostEndpoint && a.SSHHost == b.SSHHost && a.TemplateID == b.TemplateID && a.Expiry == b.Expiry &&
		a.RequestLimit == b.RequestLimit && a.RequestWindow == b.RequestWindow && a.LinkLocal == b.LinkLocal &&
		a.Name == b.Name && a.Kind == b.Kind && a.Port == b.Port && a.Image == b.Image && a.Runtime == b.Runtime && a.Device == b.Device &&
		slices.Equal(a.Methods, b.Methods)
}
