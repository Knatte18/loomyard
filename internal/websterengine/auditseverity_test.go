// auditseverity_test.go checks that the finding Keys CheckParent assigns are stable.

package websterengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCheckParent_KeysDistinctAndStable(t *testing.T) {
	tiergate.Require(t, 0)
	audit := shuttleengine.ForkAudit{
		NamedSpawns:  2,
		ParentWrites: []string{"/w/a.go", "/w/b.go"},
	}
	first := CheckParent(audit, "/w/o.yaml", "/w/s.md", nil, "/w", NeverMatches{})
	audit.NamedSpawns = 3
	audit.ParentWrites = append(audit.ParentWrites, "/w/c.go")
	grown := CheckParent(audit, "/w/o.yaml", "/w/s.md", nil, "/w", NeverMatches{})

	seen := map[string]bool{}
	for _, v := range first {
		if v.Key == "" || seen[v.Key] {
			t.Fatalf("key %q empty or repeated in %v", v.Key, first)
		}
		seen[v.Key] = true
	}
	if len(first) != 4 || len(grown) != 6 {
		t.Fatalf("violations = %d then %d; want 4 then 6", len(first), len(grown))
	}
	grownKeys := map[string]bool{}
	for _, v := range grown {
		grownKeys[v.Key] = true
	}
	for k := range seen {
		if !grownKeys[k] {
			t.Errorf("key %q did not survive the audit growing", k)
		}
	}
}
