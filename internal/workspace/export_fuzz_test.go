package workspace

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/gitformat"
)

func FuzzParseRefList(f *testing.F) {
	sha1, sha256 := strings.Repeat("a", 40), strings.Repeat("b", 64)
	// `git for-each-ref --format='%(objectname) %(refname)'` output from Linux and Windows guests.
	f.Add(sha1+" refs/heads/main\n"+sha1+" refs/remotes/origin/main\n"+sha1+" refs/tags/v1.0", false)
	f.Add(sha1+" refs/heads/main\r\n"+sha1+" refs/heads/kb-1", false)
	f.Add(sha256+" refs/heads/main", true)
	f.Add(sha1+" refs/heads/a\n"+sha1+" refs/heads/a", false)
	f.Add(sha1+" refs/heads/caf\xc3", false)
	f.Add("", false)
	var many strings.Builder
	for i := range maxEntries + 1 {
		fmt.Fprintf(&many, "%s refs/tags/t%d\n", sha1, i)
	}
	f.Add(strings.TrimSuffix(many.String(), "\n"), false)
	f.Fuzz(func(t *testing.T, list string, useSHA256 bool) {
		format := gitformat.SHA1
		if useSHA256 {
			format = gitformat.SHA256
		}
		refs, err := parseRefList(list, format)
		if err != nil {
			return
		}
		if len(refs) > maxEntries {
			t.Fatalf("accepted %d refs", len(refs))
		}
		for name, oid := range refs {
			if gitformat.FromOID(oid) != format || !strings.HasPrefix(name, "refs/") || len(name) > 1024 || !utf8Ref(name) {
				t.Fatalf("accepted ref %q at %q", name, oid)
			}
		}
		// The export receipt must record exactly the refs that were accepted.
		data, err := json.Marshal(refs)
		var back map[string]string
		if err != nil || json.Unmarshal(data, &back) != nil || !maps.Equal(refs, back) {
			t.Fatalf("refs do not round-trip through the receipt: %q", data)
		}
	})
}
