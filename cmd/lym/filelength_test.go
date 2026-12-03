// filelength_test.go guards `PATTERN-file-length`:
// a production Go file under internal/ or cmd/ holds at most fileLengthCap lines,
// and a file over the cap holds the lines its ratchet entry records, never more.

package main

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fileLengthCap is the most lines a production Go file may hold.
const fileLengthCap = 1000

// fileLengthRoots are the directories whose production Go files the cap binds.
var fileLengthRoots = []string{"internal", "cmd"}

// fileLengthRatchet maps each production Go file over fileLengthCap to its line count.
// A listed file may only shrink: its entry is lowered to its new count as it does,
// and the entry goes once the file is at or under the cap, or the file is gone.
var fileLengthRatchet = map[string]int{
	"internal/battencli/arm.go":               1223,
	"internal/battencli/wire.go":              1824,
	"internal/battenshed/innerrun.go":         1275,
	"internal/beamcli/cli.go":                 1060,
	"internal/beamcli/dobbydeps.go":           1611,
	"internal/boardcli/cli.go":                1605,
	"internal/boardengine/render.go":          1164,
	"internal/boardengine/store.go":           1455,
	"internal/burlerengine/cluster.go":        1005,
	"internal/creelcli/cli.go":                1058,
	"internal/creelengine/fold.go":            1004,
	"internal/creelengine/verbs.go":           1631,
	"internal/driftengine/verify.go":          1445,
	"internal/fabriccli/fabric.go":            1132,
	"internal/fabricengine/destroy.go":        2986,
	"internal/fabricengine/pushclassified.go": 1098,
	"internal/gatecli/detachfront.go":         1063,
	"internal/gatecli/doc.go":                 1035,
	"internal/gatecli/run.go":                 1143,
	"internal/gatecli/scope.go":               1083,
	"internal/gatecli/tierrun.go":             1144,
	"internal/gateslot/runlog.go":             1090,
	"internal/landingshed/finalize.go":        1819,
	"internal/loomcli/checklist.go":           1032,
	"internal/loomcli/decision.go":            2374,
	"internal/loomcli/landingdeps.go":         1395,
	"internal/loomcli/wiring.go":              1725,
	"internal/loomengine/config.go":           1012,
	"internal/orchcli/start.go":               1055,
	"internal/orchengine/watcher.go":          1783,
	"internal/pairteardown/teardown.go":       1109,
	"internal/planparser/validate.go":         1461,
	"internal/reedengine/lifecycle.go":        1357,
	"internal/shedadapters/bouncer.go":        2412,
	"internal/sheddriver/drive.go":            1399,
	"internal/shellguard/rows.go":             1049,
	"internal/shuttleengine/run.go":           2018,
	"internal/shuttleengine/send.go":          1088,
	"internal/shuttleengine/wait.go":          2216,
	"internal/websterengine/recoverbatch.go":  1037,
	"internal/websterengine/runlevel.go":      1494,
}

// fileLengthMinFiles is the vacuous-scan floor for the production Go files the guard counts.
const fileLengthMinFiles = 1000

// lineCount returns the number of lines in data, a last line without a newline included.
func lineCount(data []byte) int {
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}

// fileLengthFailures returns one sorted failure line per file that breaks the cap or its ratchet entry.
// It also returns one per ratchet entry whose file is gone or no longer over the cap.
// lengths maps each scanned file's slash path to its line count.
func fileLengthFailures(lengths, ratchet map[string]int) []string {
	var failures []string
	for rel, lines := range lengths {
		listed, ok := ratchet[rel]
		switch {
		case !ok && lines > fileLengthCap:
			failures = append(failures, fmt.Sprintf("%s: %d lines, past the %d-line cap; split the file", rel, lines, fileLengthCap))
		case !ok:
		case lines <= fileLengthCap:
			failures = append(failures, fmt.Sprintf("%s: %d lines, within the %d-line cap; remove its ratchet entry", rel, lines, fileLengthCap))
		case lines > listed:
			failures = append(failures, fmt.Sprintf("%s: %d lines, past its ratchet entry of %d; cut it to %d lines or fewer, or split the file", rel, lines, listed, listed))
		case lines < listed:
			failures = append(failures, fmt.Sprintf("%s: %d lines, under its ratchet entry of %d; lower the entry to %d", rel, lines, listed, lines))
		}
	}
	for rel := range ratchet {
		if _, ok := lengths[rel]; !ok {
			failures = append(failures, fmt.Sprintf("%s: no such production Go file; remove its ratchet entry", rel))
		}
	}
	sort.Strings(failures)
	return failures
}

// TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet holds production Go files to their allowed length.
// It fails for each file under internal/ or cmd/ past the line cap or its ratchet entry.
// It also fails for each ratchet entry that no longer matches its file.
//
//lym:guard
//lym:only parent-align finalize
func TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	lengths := map[string]int{}
	scanned := scankit.Walk(t, scankit.Options{Roots: fileLengthRoots}, func(f *scankit.File) {
		lengths[f.Rel] = lineCount(f.Data)
	})
	scankit.RequireFloor(t, scanned, fileLengthMinFiles, "production Go file length scan")
	if failures := fileLengthFailures(lengths, fileLengthRatchet); len(failures) > 0 {
		t.Errorf("`PATTERN-file-length` violated:\n%s", strings.Join(failures, "\n"))
	}
}

func TestFileLength_FailuresNameTheFix(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		lengths map[string]int
		ratchet map[string]int
		want    []string
	}{
		{"UnlistedAtCap", map[string]int{"a.go": 1000}, nil, nil},
		{"UnlistedPastCap", map[string]int{"a.go": 1001}, nil, []string{"a.go: 1001 lines, past the 1000-line cap; split the file"}},
		{"ListedAtEntry", map[string]int{"a.go": 1500}, map[string]int{"a.go": 1500}, nil},
		{"ListedGrew", map[string]int{"a.go": 1501}, map[string]int{"a.go": 1500}, []string{"a.go: 1501 lines, past its ratchet entry of 1500; cut it to 1500 lines or fewer, or split the file"}},
		{"ListedShrankStillPastCap", map[string]int{"a.go": 1400}, map[string]int{"a.go": 1500}, []string{"a.go: 1400 lines, under its ratchet entry of 1500; lower the entry to 1400"}},
		{"ListedShrankToCap", map[string]int{"a.go": 1000}, map[string]int{"a.go": 1500}, []string{"a.go: 1000 lines, within the 1000-line cap; remove its ratchet entry"}},
		{"ListedGone", map[string]int{"b.go": 10}, map[string]int{"a.go": 1500}, []string{"a.go: no such production Go file; remove its ratchet entry"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fileLengthFailures(tt.lengths, tt.ratchet)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("fileLengthFailures(%v, %v) = %q; want %q", tt.lengths, tt.ratchet, got, tt.want)
			}
		})
	}
}
