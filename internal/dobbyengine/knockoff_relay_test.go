// knockoff_relay_test.go pins a halt on an operator's step at autonomy full across the dobby and its run relay:
// the hold and the user note, and that no Slack post, chase, nudge or piecer follows.

package dobbyengine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// quietCreel is a creel with an empty mailbox that takes every post.
type quietCreel struct{}

func (quietCreel) ReadAll(func([]creelengine.Message) error) error                { return nil }
func (quietCreel) PostTagged(string, string, creelengine.PostTags) (int64, error) { return 1, nil }
func (quietCreel) Ask(string, string, creelengine.PostTags) (int64, error)        { return 1, nil }
func (quietCreel) Reply(int64, string) (int64, error)                             { return 1, nil }
func (quietCreel) SettleUnanswered(int64) error                                   { return nil }
func (quietCreel) MarkHeld([]int64) error                                         { return nil }
func (quietCreel) Log(creelengine.LogFilter) ([]creelengine.LogEntry, error)      { return nil, nil }

func TestOperatorStepHalt_HoldsTheRunAndNotesTheStepOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		haltKey  = "Code-Review/k1"
		step     = "approve it with `lym claude login A` from your own terminal"
		noteSlug = "step-task-code-review-k1"
		handBack = "task halted; class: operator-step; settle: operator; halts_at_row: 1; halt: " + haltKey
	)
	stepError := "way forward: none yet; the session's command is refused; way forward: approve it with `lym claude login A`\nfrom your own terminal"

	tests := []struct {
		name       string
		handedBack bool
	}{
		{"HandedBackToTheRelay", true},
		{"HandBackNeverReachesTheRelay", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			stencilkit.SeedInto(t, root)

			var relay *relayengine.Relay
			var chases, holds []string
			dobby := dobbyengine.NewOperatorHalt(t, haltKey, stepError, func(ctx context.Context, slug, line string) error {
				chases = append(chases, line)
				return relay.Hand(ctx, relayengine.Item{Kind: relayengine.KindChase, Slug: slug, Line: line})
			}, func(ctx context.Context, slug, haltKey, errorText string) error {
				return relay.HoldOperatorStep(ctx, slug, haltKey, errorText)
			})
			var noteBodies []string
			relay = relayengine.New(relayengine.Deps{
				Creel:       quietCreel{},
				Sender:      "ly:RELAY",
				Orch:        func() (string, bool) { return "ly:orch", true },
				Level:       func(string) stopclass.Reading { return stopclass.Reading{Level: stopclass.LevelFull, Read: true} },
				Runs:        func() ([]string, bool) { return []string{"task"}, true },
				StencilsDir: root,
				Paths:       relayengine.PathsAt(t.TempDir()),
				RunState: func(string) (relayengine.RunStatus, bool, error) {
					return relayengine.RunStatus{State: shedengine.StateBlocked, Halt: haltKey, Error: stepError}, true, nil
				},
				Hold: func(_, note string) error {
					holds = append(holds, note)
					dobby.Cover()
					return nil
				},
				// The board holds no note until one is filed, and then answers that one.
				Verb: func(_ context.Context, envelope any, args ...string) error {
					printed := map[string]any{"ok": true}
					switch {
					case args[1] == "upsert":
						var fields struct {
							Body string `json:"body"`
						}
						if err := json.Unmarshal([]byte(args[2]), &fields); err != nil {
							return err
						}
						noteBodies = append(noteBodies, fields.Body)
					case len(noteBodies) > 0:
						printed["task"] = map[string]string{"slug": noteSlug}
					}
					raw, err := json.Marshal(printed)
					if err != nil {
						return err
					}
					return json.Unmarshal(raw, envelope)
				},
			})

			if tt.handedBack {
				item := relayengine.Item{Kind: relayengine.KindRunNotice, Slug: "task", Line: handBack, Sender: "ly:DOBBY"}
				if err := relay.Hand(context.Background(), item); err != nil {
					t.Fatalf("Hand(hand-back) = %v; want nil", err)
				}
			}
			dobby.Probe(time.Minute)
			dobby.Probe(time.Hour)
			for range 2 {
				if err := relay.Tick(context.Background(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
					t.Fatalf("Tick() = %v; want nil", err)
				}
			}

			if len(holds) != 1 || !strings.Contains(holds[0], step) {
				t.Errorf("holds = %q; want one whose reason names the step %q", holds, step)
			}
			if len(noteBodies) != 1 {
				t.Fatalf("the relay filed %d user notes; want 1", len(noteBodies))
			}
			if posts := dobby.SlackPosts(); len(posts) != 0 {
				t.Errorf("Slack posts = %q; want none", posts)
			}
			for _, want := range []string{
				step,
				"`lym board set-status '{\"slug\":\"" + noteSlug + "\",\"status\":\"done\"}'`",
				"`lym tender resume task`",
				"`lym loom resume`",
			} {
				if !strings.Contains(noteBodies[0], want) {
					t.Errorf("the user note lacks %q:\n%s", want, noteBodies[0])
				}
			}
			if len(chases) != 0 || dobby.Nudges() != 0 || dobby.Piecers() != 0 {
				t.Errorf("chases = %q, nudges = %d, piecers = %d over the held run; want none", chases, dobby.Nudges(), dobby.Piecers())
			}
		})
	}
}
