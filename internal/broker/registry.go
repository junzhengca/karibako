package broker

import (
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	goModuleResource = regexp.MustCompile(`^/[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+(/([a-z0-9_~-]|![a-z])([a-z0-9_.~-]|![a-z])*)*(/@latest|/@v/(list|v[0-9]+\.[0-9]+\.[0-9]+[a-zA-Z0-9.+-]*\.(mod|info|zip)))$`)
	pythonIndex      = regexp.MustCompile(`^/simple/[a-z0-9]+(-[a-z0-9]+)*/$`)
	pythonArchive    = regexp.MustCompile(`^/packages/([A-Za-z0-9][A-Za-z0-9._-]*/)*[A-Za-z0-9][A-Za-z0-9._-]*\.(whl|tar\.gz|zip)(\.metadata)?$`)
)

func registryPath(kind string, req *http.Request) (string, bool) {
	resource := req.URL.Path
	trimmed := strings.TrimSuffix(resource, "/")
	if len(resource) > 4096 || path.Clean(trimmed) != trimmed {
		return "", false
	}
	// Only origin-form paths, and only the standard encoding of allowed characters.
	// Go's escaped module names may contain a literal or percent-encoded !.
	escaped := (&url.URL{Path: resource}).EscapedPath()
	if req.RequestURI != resource && req.RequestURI != escaped {
		return "", false
	}
	switch kind {
	case "go-proxy":
		return escaped, goModuleResource.MatchString(resource)
	case "pypi-cache":
		return escaped, pythonIndex.MatchString(resource) || pythonArchive.MatchString(resource)
	default:
		return "", false
	}
}
