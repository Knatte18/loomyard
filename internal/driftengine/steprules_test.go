// steprules_test.go tables the backup numbering and the refusal of a missing step dir.

package driftengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStepRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	numbers := []struct {
		name  string
		taken []string
		want  int
	}{
		{"no backup yet", nil, 1},
		{"first backup taken", []string{"baseline.1"}, 2},
		{"first metadata dir taken alone", []string{"baseline.1.meta"}, 2},
		{"gap between taken numbers", []string{"baseline.1", "baseline.3"}, 2},
		{"another base's numbers taken", []string{"current.1", "current.2.meta"}, 1},
	}
	for _, tt := range numbers {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := backupNumber(backupFacts{base: "baseline", taken: tt.taken}); got != tt.want {
				t.Errorf("backupNumber(%v) = %d; want %d", tt.taken, got, tt.want)
			}
		})
	}

	refusals := []struct {
		name    string
		step    string
		site    string
		wantKey string
		wantEnd string
	}{
		{"capture site", stepCapture, siteCapture, "drift.capture.dir", "from the prime, then lym drift capture and lym loom resume"},
		{"compare site", stepCompare, siteCompare, "drift.compare.dir", "from the prime, then lym loom resume"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := missingDirRefusal(stepRun{Name: tt.step, Site: tt.site}, errors.New("no such directory")).Error()
			wantWrite := "lym config drift --set " + tt.step + ".dir=<dir> " + tt.wantEnd
			if !strings.Contains(got, `config key "`+tt.wantKey+`"`) || !strings.HasSuffix(got, wantWrite) {
				t.Errorf("missingDirRefusal(%s) = %q; want the key %q and the ending %q", tt.site, got, tt.wantKey, wantWrite)
			}
		})
	}
}
