// seats_test.go launches every seat of the catalog on both engines and compares the manifests.

package shuttleparity

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSeats_CodexManifestHoldsClaudes pins that a seat's Codex launch lacks no compared item of its Claude launch.
// It sets CLAUDE_CONFIG_DIR, HOME and the process passage reader, so neither it nor its subtests run in parallel.
//
//lym:guard
func TestSeats_CodexManifestHoldsClaudes(t *testing.T) {
	tiergate.Require(t, 0)

	fx := newParityFixture(t)
	engines, err := shuttleengines.NewWithSeams(fx.cfg, fx.env.Dirs, shuttleengines.LaunchSeams{RunHook: UnrunHooks, SandboxProbe: ConfiguredSandbox})
	if err != nil {
		t.Fatalf("NewWithSeams() error: %v", err)
	}
	seats, failures := seatsOf(fx.env, seatTables)
	for _, failure := range failures {
		t.Error(failure)
	}

	specs := make([]map[string]shuttleengine.Spec, len(seats))
	var skills []string
	for i, seat := range seats {
		specs[i] = map[string]shuttleengine.Spec{}
		for _, engine := range engines.Names() {
			spec, err := seat.Specs(engine)
			if err != nil {
				t.Fatalf("seat %s: Specs(%q) error: %v", seat.Name, engine, err)
			}
			specs[i][engine] = spec
			named := spec.Skills
			if spec.ConfigRole != "" {
				named, err = fx.cfg.Agents.Skills(spec.ConfigRole, spec.Skills)
				if err != nil {
					t.Fatalf("seat %s: Skills() error: %v", seat.Name, err)
				}
			}
			skills = append(skills, named...)
		}
	}
	slices.Sort(skills)
	fx.addSkills(t, slices.Compact(skills))

	for i, seat := range seats {
		t.Run(seat.Name, func(t *testing.T) {
			manifests, err := PrepareEach(engines, specs[i], fx.cfg, fx.env.StencilsDir, t.TempDir())
			if err != nil {
				t.Fatalf("PrepareEach() error: %v", err)
			}
			for _, item := range Compare(engines, manifests) {
				t.Errorf("seat %s: the %s manifest lacks %s %q; way forward: give the Codex engine a delivery for each missing item in internal/shuttleengine/codexengine",
					seat.Name, ComparedEngine, item.Channel, item.Key)
			}
			sandboxed := slices.ContainsFunc(manifests[ComparedEngine].Items, func(item shuttleengine.ManifestItem) bool {
				return item.Channel == shuttleengine.ChannelSettings && item.Detail == "workspace-write"
			})
			if !sandboxed {
				t.Errorf("seat %s: the %s manifest lists no workspace-write sandbox setting: %v", seat.Name, ComparedEngine, manifests[ComparedEngine].Items)
			}
		})
	}
}
