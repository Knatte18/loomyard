// verifywindow_test.go — tier 0 tests for telling a judge session's change from another process's by modification time.

package driftengine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testWindowOpened is when every test judge session of the window tests opens.
var testWindowOpened = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// TestJudgeChange covers which file modifications the guard lays at the judge session's door.
func TestJudgeChange(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(minutes int) time.Time { return testWindowOpened.Add(time.Duration(minutes) * time.Minute) }
	opened := SessionMark{Open: true, OpenedAt: stamp(testWindowOpened)}
	withMark := func(change func(mark *SessionMark)) SessionMark {
		mark := opened
		change(&mark)
		return mark
	}
	tests := []struct {
		name     string
		modified time.Time
		noFile   bool
		mark     SessionMark
		idle     []idleSpan
		wantText string
		want     bool
	}{
		{
			name: "InsideTheWindow", modified: at(5), mark: opened,
			wantText: " (modified at 2026-01-02T03:05:00Z, inside the judge session's window from 2026-01-02T03:00:00Z to 2026-01-02T03:10:00Z, so by the judge session or a process working beside it)",
			want:     true,
		},
		{name: "NoFileToDateIsTheSessions", noFile: true, mark: opened, want: true},
		{name: "BeforeTheSessionOpened", modified: at(-60), mark: opened},
		{name: "BeforeTheLatestCheckThatFoundNothing", modified: at(3), mark: withMark(func(m *SessionMark) { m.CheckedAt = stamp(at(4)) })},
		{name: "AfterTheGuardHalted", modified: at(8), mark: withMark(func(m *SessionMark) { m.GuardHalt = &GuardHalt{At: stamp(at(6))} })},
		{
			name: "WithinTheHaltsSecondOfGrace", modified: at(6).Add(500 * time.Millisecond),
			mark:     withMark(func(m *SessionMark) { m.GuardHalt = &GuardHalt{At: stamp(at(6))} }),
			wantText: " (modified at 2026-01-02T03:06:00Z, inside the judge session's window from 2026-01-02T03:00:00Z to 2026-01-02T03:06:00Z, so by the judge session or a process working beside it)",
			want:     true,
		},
		{name: "AfterTheJudgeEnded", modified: at(8), mark: withMark(func(m *SessionMark) { m.EndedAt = stamp(at(6)) })},
		{name: "WhileTheJudgeWaitedOnItsAsk", modified: at(5), mark: opened, idle: []idleSpan{{from: at(2), to: at(7)}}},
		{
			name: "AfterTheAskWasAnswered", modified: at(8), mark: opened, idle: []idleSpan{{from: at(2), to: at(7)}},
			wantText: " (modified at 2026-01-02T03:08:00Z, inside the judge session's window from 2026-01-02T03:00:00Z to 2026-01-02T03:10:00Z, so by the judge session or a process working beside it)",
			want:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// A deleted path or a moved HEAD carries no file, which a change names by an empty path.
			path := ""
			if !tt.noFile {
				path = filepath.Join(t.TempDir(), "a.go")
				writeTestFile(t, filepath.Dir(path), "a.go", "edited")
				if err := os.Chtimes(path, tt.modified, tt.modified); err != nil {
					t.Fatal(err)
				}
			}

			text, judges := judgeChange(path, tt.mark, tt.idle, at(10))

			if text != tt.wantText || judges != tt.want {
				t.Errorf("judgeChange() = %q, %v; want %q, %v", text, judges, tt.wantText, tt.want)
			}
		})
	}
}

// TestJudgeAskSpans covers the spans the judge spawn sat waiting on its asks to the run's parent.
func TestJudgeAskSpans(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(minutes int) time.Time { return testWindowOpened.Add(time.Duration(minutes) * time.Minute) }
	seat := &JudgeParentSeat{Files: burlerengine.ParentReviewFilesOf(t.TempDir())}
	record := func(seed string, state burlerengine.ParentAskState, asked time.Time) burlerengine.ParentAsk {
		t.Helper()
		ask, err := burlerengine.RecordParentAsk(seat.Files, burlerengine.ParentAsk{Round: 1, Seed: seed, State: state, AskedAt: asked, Deadline: asked.Add(10 * time.Minute)})
		if err != nil {
			t.Fatalf("RecordParentAsk() = _, %v; want nil error", err)
		}
		return ask
	}
	own := judgeAskSeed("spawn-1")
	answered := record(own, burlerengine.ParentAskOpen, at(0))
	if _, err := burlerengine.AnswerParentAsk(seat.Files, answered.Number, at(4), nil); err != nil {
		t.Fatalf("AnswerParentAsk() = _, %v; want nil error", err)
	}
	timedOut := record(own, burlerengine.ParentAskOpen, at(20))
	if _, _, err := burlerengine.EndParentAsk(seat.Files, timedOut.Number, burlerengine.ParentAskTimeout, "deadline"); err != nil {
		t.Fatalf("EndParentAsk() = _, _, %v; want nil error", err)
	}
	record(own, burlerengine.ParentAskNotSent, at(35))
	record(judgeAskSeed("spawn-2"), burlerengine.ParentAskOpen, at(38))
	record(own, burlerengine.ParentAskOpen, at(40))

	got, err := judgeAskSpans(seat, "spawn-1", at(45))
	if err != nil {
		t.Fatalf("judgeAskSpans() = _, %v; want nil error", err)
	}
	want := []idleSpan{{from: at(0), to: at(4)}, {from: at(20), to: at(30)}, {from: at(40), to: at(45)}}
	sameSpan := func(a, b idleSpan) bool { return a.from.Equal(b.from) && a.to.Equal(b.to) }
	if !slices.EqualFunc(got, want, sameSpan) {
		t.Errorf("judgeAskSpans() = %v; want %v", got, want)
	}
	if none, err := judgeAskSpans(nil, "spawn-1", at(45)); err != nil || none != nil {
		t.Errorf("judgeAskSpans(nil seat) = %v, %v; want none", none, err)
	}
}
