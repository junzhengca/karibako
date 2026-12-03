package workspace

import "io"

// ExportPatchFor writes the staged and unstaged tracked changes against guest HEAD.
func ExportPatchFor(run Remote, guestOS string, out, stderr io.Writer) error {
	return run([]string{
		"git", "--no-optional-locks", "--no-replace-objects", "-C", workspaceDir(guestOS),
		"diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-color",
		"--no-renames", "--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "HEAD", "--",
	}, nil, out, stderr)
}
