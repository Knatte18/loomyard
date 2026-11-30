// manifest_test.go pins what `lym shuttle manifest` prints and exits with for each kind of report.

package shuttlecli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestManifestCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	manifests := map[string]shuttleengine.Manifest{
		shuttleparity.ReferenceEngine: {Engine: shuttleparity.ReferenceEngine},
		shuttleparity.ComparedEngine:  {Engine: shuttleparity.ComparedEngine},
	}
	reports := map[string]shuttleparity.ManifestReport{
		"matching": {Seat: "matching", Manifests: manifests},
		"lacking": {
			Seat:      "lacking",
			Manifests: manifests,
			Missing:   []shuttleengine.ManifestItem{{Channel: shuttleengine.ChannelStandingPassage, Key: "shared"}},
		},
		"forking": {
			Seat:      "forking",
			Manifests: manifests,
			Unmet:     map[string][]shuttleengine.Requirement{shuttleparity.ComparedEngine: {shuttleengine.RequirementForks}},
		},
	}

	tests := []struct {
		name     string
		seat     string
		wantExit int
		want     []string
	}{
		{"Matching", "matching", 0, []string{`"ok":true`, `"engine":"` + shuttleparity.ReferenceEngine + `"`, `"engine":"` + shuttleparity.ComparedEngine + `"`}},
		{"MissingItem", "lacking", 1, []string{`"ok":false`, string(shuttleengine.ChannelStandingPassage) + " shared"}},
		{"UnmetRequirement", "forking", 0, []string{`"ok":true`, "engine " + shuttleparity.ComparedEngine + " cannot start this seat, unmet: " + string(shuttleengine.RequirementForks)}},
		{"ReportError", "nobody", 1, []string{`"ok":false`, "no such seat"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &shuttleCLI{manifestReport: func(name string) (shuttleparity.ManifestReport, error) {
				report, found := reports[name]
				if !found {
					return shuttleparity.ManifestReport{}, errors.New("no such seat")
				}
				return report, nil
			}}
			var out bytes.Buffer

			exit := clihelp.Execute(c.manifestCmd(), &out, []string{tt.seat})

			if exit != tt.wantExit {
				t.Errorf("manifest %s exit = %d; want %d; output: %s", tt.seat, exit, tt.wantExit, out.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("manifest %s output = %q; want it to hold %q", tt.seat, out.String(), want)
				}
			}
		})
	}
}
