// planfixture_helper_test.go holds the helpers that this package's tests share:
// readCardFile, requireExactTierRepair and deleteOrderSites.

package planglyph

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// readCardFile returns card n's own file content from dir.
func readCardFile(t *testing.T, dir string, n int, slug string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%02d-%s.md", n, slug)))
	if err != nil {
		t.Fatalf("ReadFile(card %d) failed: %v", n, err)
	}
	return string(data)
}

const driftTestTimestamp = "2026-01-01T00:00:00Z"

// requireExactTierRepair asserts that an exact-tier rename sub#Old -> sub#New was auto-repaired:
// card 1 of the plan under dir names only the new glyph,
// and the amendments file holds exactly one entry with every string of wantAmendment.
func requireExactTierRepair(t *testing.T, dir string, wantAmendment []string) {
	t.Helper()

	got := readCardFile(t, dir, 1, "card1")
	if strings.Contains(got, "sub#Old") {
		t.Errorf("card still references the old glyph after auto-repair: %s", got)
	}
	if !strings.Contains(got, "sub#New") {
		t.Errorf("card was not rewritten to the new glyph: %s", got)
	}

	amendData, readErr := os.ReadFile(filepath.Join(dir, planparser.AmendmentsFileName))
	if readErr != nil {
		t.Fatalf("read amendments file: %v", readErr)
	}
	amendText := string(amendData)
	for _, want := range wantAmendment {
		if !strings.Contains(amendText, want) {
			t.Errorf("amendments file = %q; want it to contain %q", amendText, want)
		}
	}
	if strings.Count(amendText, "OldGlyph:") != 1 {
		t.Errorf("amendments file = %q; want exactly one amendment entry", amendText)
	}
}

// blockingDeleteOrderSite and informationalDeleteOrderSite pick the location out of a delete-before-reference detail.
var (
	blockingDeleteOrderSite      = regexp.MustCompile(`still references it at (\S+:\d+) in its Edit code`)
	informationalDeleteOrderSite = regexp.MustCompile(`follows a dot in (.+), in the Edit code of card`)
)

// deleteOrderSites returns, sorted, "<severity> <location>" for each delete-before-reference finding.
// The location is read from the detail: "<file>:<line>" when blocking, "<file> at line <n>" when informational.
// A finding whose detail holds no location yields its whole detail,
// so a changed wording fails the comparison instead of passing unseen.
func deleteOrderSites(findings []Finding) []string {
	var sites []string
	for _, f := range findings {
		if f.Check != planindex.CheckDeleteBeforeReference {
			continue
		}
		pattern := blockingDeleteOrderSite
		if f.Severity == SeverityInformational {
			pattern = informationalDeleteOrderSite
		}
		location := f.Detail
		if match := pattern.FindStringSubmatch(f.Detail); match != nil {
			location = match[1]
		}
		sites = append(sites, fmt.Sprintf("%s %s", f.Severity, location))
	}
	slices.Sort(sites)
	return sites
}
