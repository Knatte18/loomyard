// barstate_test.go pins which tmux invocations a push of the status bar's computed fields makes.

package reedengine

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBarStatePushes_SetOnlyTheFieldsThatChanged pins the invocations of a push from one state to the next.
// A push that knows no state sets every field, and one session's lines go in one invocation.
// An unchanged field is not set again, and a session that left gets no invocation.
func TestBarStatePushes_SetOnlyTheFieldsThatChanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	prime := SessionBarState{Slack: "slack-on away-off", Autonomy: "autonomy-full"}
	task := SessionBarState{Slack: "away-off"}
	known := BarState{Sync: "sync: 2m · 60s", Farm: "farm up · auto", Tenting: "tenting-on", Sessions: map[string]SessionBarState{"loomyard": prime, "task-a": task}}
	primeArgv := []string{
		"set-option", "-t", "=loomyard:", "@lym_slack_state", "slack-on away-off", ";",
		"set-option", "-t", "=loomyard:", "@lym_autonomy_state", "autonomy-full",
	}
	taskArgv := []string{
		"set-option", "-t", "=task-a:", "@lym_slack_state", "away-off", ";",
		"set-option", "-t", "=task-a:", "@lym_autonomy_state", "",
	}
	tests := []struct {
		name   string
		pushed *BarState
		next   BarState
		want   []barPush
	}{
		{
			name:   "NothingKnownSetsEveryField",
			pushed: nil,
			next:   known,
			want: []barPush{
				{argv: []string{"set-option", "-g", "@lym_sync_status", "sync: 2m · 60s", ";", "set-option", "-g", "@lym_farm_status", "farm up · auto", ";", "set-option", "-g", "@lym_tenting_state", "tenting-on"}},
				{session: "loomyard", argv: primeArgv},
				{session: "task-a", argv: taskArgv},
			},
		},
		{
			name:   "AnUnchangedStateSetsNothing",
			pushed: &known,
			next:   known,
			want:   nil,
		},
		{
			name:   "AChangedSyncFieldSetsItAlone",
			pushed: &known,
			next:   BarState{Sync: "sync: 3m · 60s", Farm: known.Farm, Tenting: known.Tenting, Sessions: known.Sessions},
			want:   []barPush{{argv: []string{"set-option", "-g", "@lym_sync_status", "sync: 3m · 60s"}}},
		},
		{
			name:   "AChangedFarmFieldSetsItAlone",
			pushed: &known,
			next:   BarState{Sync: known.Sync, Farm: "farm up · auto · throttled to 14:00", Tenting: known.Tenting, Sessions: known.Sessions},
			want:   []barPush{{argv: []string{"set-option", "-g", "@lym_farm_status", "farm up · auto · throttled to 14:00"}}},
		},
		{
			name:   "AChangedTentingFieldSetsItAlone",
			pushed: &known,
			next:   BarState{Sync: known.Sync, Farm: known.Farm, Tenting: "tenting-n/a", Sessions: known.Sessions},
			want:   []barPush{{argv: []string{"set-option", "-g", "@lym_tenting_state", "tenting-n/a"}}},
		},
		{
			name:   "AChangedAutonomyLineSetsItAlone",
			pushed: &known,
			next: BarState{Sync: known.Sync, Farm: known.Farm, Tenting: known.Tenting, Sessions: map[string]SessionBarState{
				"loomyard": {Slack: prime.Slack, Autonomy: "autonomy-halts"},
				"task-a":   task,
			}},
			want: []barPush{{session: "loomyard", argv: []string{"set-option", "-t", "=loomyard:", "@lym_autonomy_state", "autonomy-halts"}}},
		},
		{
			name:   "ANewSessionGetsBothLinesAndALeftOneNone",
			pushed: &BarState{Sync: known.Sync, Farm: known.Farm, Tenting: known.Tenting, Sessions: map[string]SessionBarState{"loomyard": prime, "gone": task}},
			next:   known,
			want:   []barPush{{session: "task-a", argv: taskArgv}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := barStatePushes(tt.pushed, tt.next)
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(barPush{})); diff != "" {
				t.Errorf("barStatePushes() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
