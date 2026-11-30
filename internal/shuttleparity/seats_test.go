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
// It also pins that the Claude manifests hold an item on every compared channel,
// and that the seats include the burler round's assistant and forking ones.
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
	for i, seat := range seats {
		specs[i] = map[string]shuttleengine.Spec{}
		for _, engine := range engines.Names() {
			spec, err := seat.Specs(engine)
			if err != nil {
				t.Fatalf("seat %s: Specs(%q) error: %v", seat.Name, engine, err)
			}
			specs[i][engine] = spec
		}
	}
	fx.addSpecSkills(t, specs)

	forks := map[string]bool{}
	for i, seat := range seats {
		forks[seat.Name] = specs[i][ComparedEngine].ForkSubagents
	}
	for _, name := range []string{"solo-burler-review-assist", "fanned-burler-review-assist"} {
		if _, built := forks[name]; !built {
			t.Errorf("seat %s is not built; way forward: have buildBurlerTables ask for an assistant in both rounds", name)
		}
	}
	for _, name := range []string{"fanned-burler-review", "fanned-burler-fix"} {
		if !forks[name] {
			t.Errorf("seat %s is not built as a forking seat; way forward: have buildBurlerTables give the fanned profile its fans", name)
		}
	}

	referenceChannels := map[shuttleengine.ManifestChannel]bool{}
	for i, seat := range seats {
		t.Run(seat.Name, func(t *testing.T) {
			manifests, err := PrepareEach(engines, specs[i], fx.cfg, fx.env.StencilsDir, t.TempDir())
			if err != nil {
				t.Fatalf("PrepareEach() error: %v", err)
			}
			for _, item := range manifests[ReferenceEngine].Items {
				referenceChannels[item.Channel] = true
			}
			for _, item := range Compare(engines, manifests) {
				t.Errorf("seat %s: the %s manifest lacks %s %q; way forward: %s",
					seat.Name, ComparedEngine, item.Channel, item.Key, MissingItemWayForward)
			}
			sandboxed := slices.ContainsFunc(manifests[ComparedEngine].Items, func(item shuttleengine.ManifestItem) bool {
				return item.Channel == shuttleengine.ChannelSettings && item.Detail == "workspace-write"
			})
			if !sandboxed {
				t.Errorf("seat %s: the %s manifest lists no workspace-write sandbox setting: %v", seat.Name, ComparedEngine, manifests[ComparedEngine].Items)
			}
		})
	}

	for _, channel := range []shuttleengine.ManifestChannel{
		shuttleengine.ChannelPromptEngine, shuttleengine.ChannelEditDirective, shuttleengine.ChannelStandingPassage,
		shuttleengine.ChannelInstructionSource, shuttleengine.ChannelSkillLoad, shuttleengine.ChannelSkillListing,
		shuttleengine.ChannelPluginContext, shuttleengine.ChannelGuard, shuttleengine.ChannelBatchingNudge, shuttleengine.ChannelNotice,
	} {
		if !referenceChannels[channel] {
			t.Errorf("no %s manifest holds a %s item, so that channel is not compared; way forward: have newParityFixture write what the %s engine lists there",
				ReferenceEngine, channel, ReferenceEngine)
		}
	}
}
