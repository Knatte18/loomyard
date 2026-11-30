// parity_test.go pins the comparison, the prompt items, the shared seams, the preparation and the seat specs.
// It runs them over hand-built manifests and fake engines.

package shuttleparity

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// manifestEngine is a fake engine whose Prepare writes manifest, fails with prepareErr, or writes none.
// It meets the requirements in meets and records the spec its Prepare was handed.
type manifestEngine struct {
	shuttlefake.Engine

	manifest   *shuttleengine.Manifest
	prepareErr error
	meets      []shuttleengine.Requirement
	prepared   shuttleengine.Spec
}

func (e *manifestEngine) Prepare(runDir string, spec shuttleengine.Spec, _ shuttleengine.Config) (shuttleengine.Launch, error) {
	e.prepared = spec
	if e.prepareErr != nil || e.manifest == nil {
		return shuttleengine.Launch{}, e.prepareErr
	}
	return shuttleengine.Launch{}, shuttleengine.WriteManifest(runDir, *e.manifest)
}

func (e *manifestEngine) Supports(requirement shuttleengine.Requirement) bool {
	return slices.Contains(e.meets, requirement)
}

// fakeSet returns an engine set of the two compared names over the given fakes.
func fakeSet(reference, compared *manifestEngine) shuttleengine.EngineSet {
	return shuttleengine.NewEngineSet(ReferenceEngine, map[string]shuttleengine.Engine{ReferenceEngine: reference, ComparedEngine: compared})
}

func TestCompare(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	item := func(channel shuttleengine.ManifestChannel, key, engine string) shuttleengine.ManifestItem {
		return shuttleengine.ManifestItem{Channel: channel, Key: key, Engine: engine, Delivery: shuttleengine.DeliveryDelivered}
	}
	sharedPassage := item(shuttleengine.ChannelStandingPassage, "shared", "")
	sharedEntry := item(shuttleengine.ChannelInstructionSource, "heddle-file/shared", "")
	pluginContext := item(shuttleengine.ChannelPluginContext, "p@m/hook", "")
	omittedContext := pluginContext
	omittedContext.Delivery = shuttleengine.DeliveryOmitted
	forkDeny := item(shuttleengine.ChannelGuard, shuttleengine.WebsterForkDenyKey, "")

	comparisons := []struct {
		name          string
		reference     []shuttleengine.ManifestItem
		compared      []shuttleengine.ManifestItem
		comparedMeets []shuttleengine.Requirement
		want          []shuttleengine.ManifestItem
	}{
		{name: "AbsentSharedPassage", reference: []shuttleengine.ManifestItem{sharedPassage}, want: []shuttleengine.ManifestItem{sharedPassage}},
		{name: "AbsentSharedFileEntry", reference: []shuttleengine.ManifestItem{sharedEntry}, want: []shuttleengine.ManifestItem{sharedEntry}},
		{name: "ItemKeyedToTheReferenceEngine", reference: []shuttleengine.ManifestItem{item(shuttleengine.ChannelInstructionSource, "heddle-file/own", ReferenceEngine)}},
		{name: "OmittedPluginContextCountsPresent", reference: []shuttleengine.ManifestItem{pluginContext}, compared: []shuttleengine.ManifestItem{omittedContext}},
		{name: "ExtraComparedItem", compared: []shuttleengine.ManifestItem{sharedPassage}},
		{name: "ForkDenyOnAnEngineWithoutForks", reference: []shuttleengine.ManifestItem{forkDeny}},
		{
			name:          "ForkDenyOnAnEngineWithForks",
			reference:     []shuttleengine.ManifestItem{forkDeny},
			comparedMeets: []shuttleengine.Requirement{shuttleengine.RequirementForks},
			want:          []shuttleengine.ManifestItem{forkDeny},
		},
	}
	for _, tt := range comparisons {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Compare(fakeSet(&manifestEngine{}, &manifestEngine{meets: tt.comparedMeets}), map[string]shuttleengine.Manifest{
				ReferenceEngine: {Items: tt.reference},
				ComparedEngine:  {Items: tt.compared},
			})
			if len(got) != len(tt.want) || len(got) > 0 && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Compare() = %v; want %v", got, tt.want)
			}
		})
	}

	stencilsDir := stencilkit.Seed(t)
	directive, err := editdirective.Directive(stencilsDir, ComparedEngine)
	if err != nil {
		t.Fatalf("Directive() error: %v", err)
	}
	directiveItem := item(shuttleengine.ChannelEditDirective, "edit-directive", "")
	prompts := []struct {
		name   string
		prompt string
		want   []shuttleengine.ManifestItem
	}{
		{"PromptHoldingTheDirective", "before\n" + directive + "\nafter", []shuttleengine.ManifestItem{directiveItem}},
		{"PromptWithoutTheDirective", "a prompt", nil},
	}
	for _, tt := range prompts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := PromptItems(stencilsDir, ComparedEngine, tt.prompt)
			if err != nil {
				t.Fatalf("PromptItems() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("PromptItems() = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("Unmet", func(t *testing.T) {
		t.Parallel()
		got := Unmet(&manifestEngine{}, shuttleengine.Spec{ForkSubagents: true})
		if want := []shuttleengine.Requirement{shuttleengine.RequirementForks}; !reflect.DeepEqual(got, want) {
			t.Errorf("Unmet(forking spec) = %v; want %v", got, want)
		}
		if got := Unmet(&manifestEngine{}, shuttleengine.Spec{}); len(got) != 0 {
			t.Errorf("Unmet(plain spec) = %v; want none", got)
		}
	})

	t.Run("UnrunHooksReturnsTheUnrunErrorUnwrapped", func(t *testing.T) {
		t.Parallel()
		if _, err := UnrunHooks(shuttleengine.HookRun{}); err != shuttleengine.ErrHookUnrun {
			t.Errorf("UnrunHooks() error = %v; want shuttleengine.ErrHookUnrun itself", err)
		}
	})

	cfg := shuttleengine.Config{Agents: shuttlefake.Agents(t)}
	t.Run("PrepareEachExpandsTheRoleSkillsAndAddsThePromptItems", func(t *testing.T) {
		t.Parallel()
		reference := &manifestEngine{manifest: &shuttleengine.Manifest{}}
		compared := &manifestEngine{manifest: &shuttleengine.Manifest{Items: []shuttleengine.ManifestItem{sharedPassage}}}
		spec := shuttleengine.Spec{Prompt: directive, ConfigRole: agentconfig.RoleBurler, Skills: []string{"x:y"}}

		got, err := PrepareEach(fakeSet(reference, compared), map[string]shuttleengine.Spec{ReferenceEngine: spec, ComparedEngine: spec}, cfg, stencilsDir, t.TempDir())

		if err != nil {
			t.Fatalf("PrepareEach() error: %v", err)
		}
		wantSkills := []string{"scribe:prose", "scribe:code-quality", "scribe:testing", "x:y"}
		for name, engine := range map[string]*manifestEngine{ReferenceEngine: reference, ComparedEngine: compared} {
			if !reflect.DeepEqual(engine.prepared.Skills, wantSkills) {
				t.Errorf("%s Prepare() skills = %v; want %v", name, engine.prepared.Skills, wantSkills)
			}
		}
		if want := []shuttleengine.ManifestItem{sharedPassage, directiveItem}; !reflect.DeepEqual(got[ComparedEngine].Items, want) {
			t.Errorf("PrepareEach()[%q] items = %v; want %v", ComparedEngine, got[ComparedEngine].Items, want)
		}
	})

	refusals := []struct {
		name     string
		compared *manifestEngine
		role     agentconfig.Role
		want     []string
	}{
		{"PrepareFails", &manifestEngine{prepareErr: errors.New("boom")}, "", []string{ComparedEngine, "boom"}},
		{"PrepareWritesNoManifest", &manifestEngine{}, "", []string{ComparedEngine, "shuttleengine.WriteManifest"}},
		{"RoleWithoutASkillList", &manifestEngine{}, "nobody", []string{`"nobody"`}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set := fakeSet(&manifestEngine{manifest: &shuttleengine.Manifest{}}, tt.compared)
			spec := shuttleengine.Spec{ConfigRole: tt.role}

			_, err := PrepareEach(set, map[string]shuttleengine.Spec{ReferenceEngine: spec, ComparedEngine: spec}, cfg, stencilsDir, t.TempDir())

			if err == nil {
				t.Fatalf("PrepareEach() error = nil; want one naming %v", tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("PrepareEach() error = %q; want it to hold %q", err, want)
				}
			}
		})
	}

	const lone = "seat-test-lone"
	if err := os.WriteFile(stencilstore.Path(stencilsDir, lone), []byte("Lead {{.seat_name}}.\n"), 0o644); err != nil {
		t.Fatalf("write the stencil: %v", err)
	}
	env := SeatEnv{StencilsDir: stencilsDir, Location: &lymcwd.Location{HubPath: "/hub", WorktreeName: "w", AnchorRel: "."}, Shortname: "ly", Slug: "task"}
	fixtureTable := func(table seatengine.Table) func(SeatEnv) ([]seatengine.Table, error) {
		return func(SeatEnv) ([]seatengine.Table, error) { return []seatengine.Table{table}, nil }
	}

	t.Run("AFailingBuilderCostsOnlyItsOwnSeats", func(t *testing.T) {
		t.Parallel()
		broken := errors.New("broken builder")

		seats, failures := seatsOf(env, []seatTable{
			{Builder: "internal/a#A", Build: fixtureTable(seatengine.Table{RolePrefix: "multi", Seats: []seatengine.Seat{{}, {Name: "advisor"}}})},
			{Builder: "internal/b#B", Build: func(SeatEnv) ([]seatengine.Table, error) { return nil, broken }},
		})

		var names []string
		for _, seat := range seats {
			names = append(names, seat.Builder+" "+seat.Name)
		}
		if want := []string{"internal/a#A multi", "internal/a#A multi-advisor"}; !reflect.DeepEqual(names, want) {
			t.Errorf("seatsOf() seats = %v; want %v", names, want)
		}
		if len(failures) != 1 || !errors.Is(failures[0], broken) || !strings.Contains(failures[0].Error(), "internal/b#B") {
			t.Errorf("seatsOf() errors = %v; want one naming internal/b#B and wrapping the builder's error", failures)
		}
	})

	t.Run("ASeatSpecNamesTheEngineAlone", func(t *testing.T) {
		t.Parallel()
		table := seatengine.Table{RolePrefix: "multi", Seats: []seatengine.Seat{{
			Stencil:     lone,
			ModelChoice: shuttleengine.ModelChoice{Engine: ReferenceEngine, Model: "opus", Effort: "high", Version: "5"},
			Outputs:     []string{"/hub/w/out.md"},
		}}}
		seats, failures := seatsOf(env, []seatTable{{Builder: "internal/a#A", Build: fixtureTable(table)}})
		if len(failures) != 0 || len(seats) != 1 {
			t.Fatalf("seatsOf() = %d seats, errors %v; want one seat", len(seats), failures)
		}

		for _, engine := range []string{ReferenceEngine, ComparedEngine} {
			spec, err := seats[0].Specs(engine)
			if err != nil {
				t.Fatalf("Specs(%q) error: %v", engine, err)
			}
			if want := (shuttleengine.ModelChoice{Engine: engine}); spec.ModelChoice != want || spec.PromptEngine != engine {
				t.Errorf("Specs(%q) model choice = %+v, prompt engine %q; want %+v rendered for it", engine, spec.ModelChoice, spec.PromptEngine, want)
			}
		}
	})
}
