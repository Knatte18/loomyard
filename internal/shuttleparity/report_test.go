// report_test.go pins the one-seat report over fixture seat tables and fake engines.

package shuttleparity

import (
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const stencil = "seat-test-report"
	stencilsDir := stencilkit.Seed(t)
	// A table of more than one seat is refused unless the lead's stencil includes the chair directive.
	body := []byte("Lead {{.seat_name}}.\n{{template \"seat-directive-chair\"}}\n")
	if err := os.WriteFile(stencilstore.Path(stencilsDir, stencil), body, 0o644); err != nil {
		t.Fatalf("write the stencil: %v", err)
	}
	env := SeatEnv{StencilsDir: stencilsDir, Location: &lymcwd.Location{HubPath: "/hub", WorktreeName: "w", AnchorRel: "."}, Shortname: "ly", Slug: "task"}
	table := seatengine.Table{RolePrefix: "multi", Seats: []seatengine.Seat{
		{Stencil: stencil, Inputs: []string{"/hub/w/forker.md"}, Outputs: []string{"/hub/w/lead.md"}},
		{Name: "forker", Stencil: stencil, ForkSubagents: true, Outputs: []string{"/hub/w/forker.md"}},
	}}

	item := func(channel shuttleengine.ManifestChannel, key string, delivery shuttleengine.ManifestDelivery) shuttleengine.ManifestItem {
		return shuttleengine.ManifestItem{Channel: channel, Key: key, Delivery: delivery}
	}
	passage := item(shuttleengine.ChannelStandingPassage, "shared", shuttleengine.DeliveryDelivered)
	context := item(shuttleengine.ChannelPluginContext, "p@m/hook", shuttleengine.DeliveryDelivered)
	unrunContext := item(shuttleengine.ChannelPluginContext, "p@m/hook", shuttleengine.DeliveryOmitted)
	broken := errors.New("broken builder")

	tests := []struct {
		name        string
		seat        string
		compared    []shuttleengine.ManifestItem
		brokenEntry bool
		wantMissing []shuttleengine.ManifestItem
		wantUnmet   map[string][]shuttleengine.Requirement
		wantRefusal []string
	}{
		{name: "MatchingManifests", seat: "multi", compared: []shuttleengine.ManifestItem{passage, context}},
		{name: "LackingItem", seat: "multi", compared: []shuttleengine.ManifestItem{context}, wantMissing: []shuttleengine.ManifestItem{passage}},
		{name: "UnrunPluginContext", seat: "multi", compared: []shuttleengine.ManifestItem{passage, unrunContext}},
		{
			name:      "ForksSeatOnAnEngineWithoutForks",
			seat:      "multi-forker",
			compared:  []shuttleengine.ManifestItem{passage, context},
			wantUnmet: map[string][]shuttleengine.Requirement{ComparedEngine: {shuttleengine.RequirementForks}},
		},
		{name: "UnknownSeat", seat: "nobody", wantRefusal: []string{`"nobody"`, "multi, multi-forker"}},
		{name: "SeatBesideAFailingBuilder", seat: "multi", compared: []shuttleengine.ManifestItem{passage, context}, brokenEntry: true},
		{name: "SeatOfAFailingBuilder", seat: "broken", brokenEntry: true, wantRefusal: []string{"internal/b#B", broken.Error()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var dir string
			tables := []seatTable{{Builder: "internal/a#A", Build: func(env SeatEnv) ([]seatengine.Table, error) {
				dir = env.Dir
				return []seatengine.Table{table}, nil
			}}}
			if tt.brokenEntry {
				tables = append(tables, seatTable{Builder: "internal/b#B", Build: func(SeatEnv) ([]seatengine.Table, error) { return nil, broken }})
			}
			reference := &manifestEngine{
				manifest: &shuttleengine.Manifest{Items: []shuttleengine.ManifestItem{passage, context}},
				meets:    []shuttleengine.Requirement{shuttleengine.RequirementForks},
			}
			compared := &manifestEngine{manifest: &shuttleengine.Manifest{Items: tt.compared}}

			got, err := report(env, tables, tt.seat, fakeSet(reference, compared), shuttleengine.Config{Agents: shuttlefake.Agents(t)})

			if _, statErr := os.Stat(dir); dir == "" || !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("report() left its temporary directory %q: Stat() error = %v", dir, statErr)
			}
			if tt.wantRefusal != nil {
				if err == nil {
					t.Fatalf("report() error = nil; want one naming %v", tt.wantRefusal)
				}
				for _, want := range tt.wantRefusal {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("report() error = %q; want it to hold %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("report() error: %v", err)
			}
			if got.Seat != tt.seat || len(got.Manifests) != 2 {
				t.Errorf("report() seat = %q with %d manifests; want %q with 2", got.Seat, len(got.Manifests), tt.seat)
			}
			if len(got.Missing) != len(tt.wantMissing) || len(got.Missing) > 0 && !reflect.DeepEqual(got.Missing, tt.wantMissing) {
				t.Errorf("report() missing = %v; want %v", got.Missing, tt.wantMissing)
			}
			if len(got.Unmet) != len(tt.wantUnmet) || len(got.Unmet) > 0 && !reflect.DeepEqual(got.Unmet, tt.wantUnmet) {
				t.Errorf("report() unmet = %v; want %v", got.Unmet, tt.wantUnmet)
			}
		})
	}
}
