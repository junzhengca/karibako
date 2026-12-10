package workspace

import (
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// secretScanBytes bounds the content read per file when looking for secrets.
const secretScanBytes = 64 << 10

var (
	privateKeyHeader = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	npmToken         = regexp.MustCompile(`(?m)^\s*(//\S*:)?_(authToken|auth|password)\s*=`)
)

// SecretFinding is a snapshot or included path that probably holds a secret.
type SecretFinding struct {
	Path    string `json:"path"`
	Rule    string `json:"rule"`
	Allowed bool   `json:"allowed"`
}

// secretRule names the built-in rule that name or the first secretScanBytes of
// head match, or returns "" for an ordinary file.
func secretRule(name string, head []byte) string {
	base := strings.ToLower(path.Base(name))
	switch {
	case strings.HasPrefix(base, ".env"):
		return "dotenv file"
	case strings.HasSuffix(base, ".pem"):
		return "PEM file"
	case strings.HasSuffix("/"+strings.ToLower(name), "/.aws/credentials"):
		return "AWS credentials file"
	case base == "id_rsa" || base == "id_dsa" || base == "id_ecdsa" || base == "id_ed25519":
		return "SSH private key file"
	case privateKeyHeader.Match(head):
		return "private key header"
	case base == ".npmrc" && npmToken.Match(head):
		return "npm token"
	}
	return ""
}

// headBuffer keeps at most secretScanBytes of what is written through it.
type headBuffer struct{ b []byte }

func (h *headBuffer) Write(p []byte) (int, error) {
	if left := secretScanBytes - len(h.b); left > 0 {
		h.b = append(h.b, p[:min(left, len(p))]...)
	}
	return len(p), nil
}

// AllowSecrets marks findings named by allowed and reports any left unapproved.
func AllowSecrets(findings []SecretFinding, allowed []string) error {
	var blocked []string
	for i := range findings {
		for _, name := range allowed {
			if findings[i].Path == name {
				findings[i].Allowed = true
			}
		}
		if !findings[i].Allowed {
			blocked = append(blocked, fmt.Sprintf("%s (%s)", findings[i].Path, findings[i].Rule))
		}
	}
	if len(blocked) == 0 {
		return nil
	}
	return fmt.Errorf("import stopped before boot: likely secrets in %s; leave each out of the import (--exclude PATH with --snapshot, or drop its --include) or approve it with --allow-secret PATH", strings.Join(blocked, ", "))
}

// SecretFindings scans the first secretScanBytes of each approved file.
func (files ApprovedFiles) SecretFindings() ([]SecretFinding, error) {
	var findings []SecretFinding
	for _, entry := range files {
		var head headBuffer
		if _, err := io.Copy(&head, io.NewSectionReader(entry.file, 0, secretScanBytes)); err != nil {
			return nil, fmt.Errorf("scan approved file %q: %w", entry.name, err)
		}
		if rule := secretRule(entry.name, head.b); rule != "" {
			findings = append(findings, SecretFinding{Path: entry.name, Rule: rule})
		}
	}
	return findings, nil
}
