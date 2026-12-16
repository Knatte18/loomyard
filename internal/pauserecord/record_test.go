// record_test.go pins the pause record's read, locked update, coverage and interval behavior.

package pauserecord

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var epoch = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

func TestRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.json")
	undecodable := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(valid, []byte(`{"live":[{"scope":"hub","caller":"EXTERNAL","paused_at":"2026-01-10T12:00:00Z"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(undecodable, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		path      string
		wantLive  int
		wantError string
	}{
		{"missing file reads empty", filepath.Join(dir, "missing.json"), 0, ""},
		{"valid file decodes", valid, 1, ""},
		{"undecodable file names its path", undecodable, 0, undecodable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record, err := Read(tt.path)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("Read error = %v, want one naming %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if len(record.Live) != tt.wantLive {
				t.Fatalf("live entries = %d, want %d", len(record.Live), tt.wantLive)
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("creates the file and its directory", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "nested", RecordFileName)
		_, err := Update(path, epoch, func(r *Record) error {
			r.Live = append(r.Live, Entry{Scope: ScopeHub, PausedAt: epoch})
			return nil
		})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		record, err := Read(path)
		if err != nil || len(record.Live) != 1 || record.Live[0].Scope != ScopeHub {
			t.Fatalf("Read after Update = %+v, %v; want the hub entry", record, err)
		}
	})

	t.Run("a mutate error writes nothing", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), RecordFileName)
		if _, err := Update(path, epoch, func(r *Record) error {
			r.Live = append(r.Live, Entry{Scope: "a"})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		wantErr := errors.New("refused")
		_, err = Update(path, epoch, func(r *Record) error {
			r.Live = nil
			return wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("Update error = %v, want %v", err, wantErr)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatalf("file changed on a mutate error:\nbefore %s\nafter  %s", before, after)
		}
	})

	t.Run("prunes a resumed entry past retention and keeps a younger one", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), RecordFileName)
		record, err := Update(path, epoch, func(r *Record) error {
			r.Resumed = []Entry{
				{Scope: "old", ResumedAt: epoch.Add(-Retention - time.Hour)},
				{Scope: "young", ResumedAt: epoch.Add(-Retention + time.Hour)},
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if len(record.Resumed) != 1 || record.Resumed[0].Scope != "young" {
			t.Fatalf("resumed = %+v, want only the young entry", record.Resumed)
		}
	})

	t.Run("keeps keys the record types do not declare", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), RecordFileName)
		seed := `{"future_top":1,"live":[{"scope":"a","future_entry":"x"}]}`
		if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Update(path, epoch, func(r *Record) error {
			r.Live = append(r.Live, Entry{Scope: "b"})
			return nil
		}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{`"future_top"`, `"future_entry"`} {
			if !strings.Contains(string(data), key) {
				t.Errorf("record after Update lost %s:\n%s", key, data)
			}
		}
	})

	t.Run("keeps keys of an entry that shifts index when an earlier one is removed", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			seed   string
			mutate func(r *Record)
		}{
			{
				name: "live entry behind a lifted one",
				seed: `{"live":[{"scope":"a"},{"scope":"b","future_entry":"x"}]}`,
				mutate: func(r *Record) {
					r.Live = r.Live[1:]
				},
			},
			{
				name: "resumed entry behind an expired one",
				seed: `{"resumed":[{"scope":"old","resumed_at":"2000-01-01T00:00:00Z"},{"scope":"young","resumed_at":"2030-01-01T00:00:00Z","future_entry":"x"}]}`,
				mutate: func(r *Record) {
					r.Live = nil
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), RecordFileName)
				if err := os.WriteFile(path, []byte(tt.seed), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := Update(path, epoch, func(r *Record) error {
					tt.mutate(r)
					return nil
				}); err != nil {
					t.Fatalf("Update: %v", err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(data), `"future_entry"`) {
					t.Errorf("record after Update lost the shifted entry's key:\n%s", data)
				}
			})
		}
	})

	t.Run("concurrent updates each keep their entry", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), RecordFileName)
		var wg sync.WaitGroup
		for _, scope := range []string{"a", "b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := Update(path, epoch, func(r *Record) error {
					r.Live = append(r.Live, Entry{Scope: scope})
					return nil
				}); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		record, err := Read(path)
		if err != nil || len(record.Live) != 2 {
			t.Fatalf("Read = %+v, %v; want both entries", record, err)
		}
	})
}

func TestCovering(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := Entry{Scope: ScopeHub, PausedAt: epoch}
	slugEntry := Entry{Scope: "a", PausedAt: epoch.Add(time.Minute)}
	olderSlugEntry := Entry{Scope: "a", PausedAt: epoch.Add(-time.Minute)}

	tests := []struct {
		name      string
		live      []Entry
		slug      string
		wantScope string
		wantFound bool
	}{
		{"hub entry covers a slug", []Entry{hub}, "a", ScopeHub, true},
		{"slug entry covers its slug", []Entry{slugEntry}, "a", "a", true},
		{"slug entry leaves another slug", []Entry{slugEntry}, "b", "", false},
		{"oldest of hub and slug entries wins", []Entry{hub, olderSlugEntry}, "a", "a", true},
		{"hub is oldest when it was first", []Entry{slugEntry, hub}, "a", ScopeHub, true},
		{"no entry covers nothing", nil, "a", "", false},
		{"empty slug is covered by a hub entry", []Entry{hub}, "", ScopeHub, true},
		{"empty slug is not covered by a slug entry", []Entry{slugEntry}, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := Record{Live: tt.live}.Covering(tt.slug)
			if found != tt.wantFound || got.Scope != tt.wantScope {
				t.Fatalf("Covering(%q) = %q, %v; want %q, %v", tt.slug, got.Scope, found, tt.wantScope, tt.wantFound)
			}
		})
	}
}

func TestOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	record := Record{Live: []Entry{{Scope: "a", Sessions: []Session{{GUID: "g1"}, {GUID: "g2"}}}}}
	if entry, ok := record.Owner("g2"); !ok || entry.Scope != "a" {
		t.Fatalf("Owner(g2) = %+v, %v; want entry a", entry, ok)
	}
	if _, ok := record.Owner("other"); ok {
		t.Fatal("Owner(other) found an entry")
	}
}

func TestLatestResumed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	own := Entry{Scope: "a", PausedAt: epoch, ResumedAt: epoch.Add(time.Minute)}
	hub := Entry{Scope: ScopeHub, PausedAt: epoch, ResumedAt: epoch.Add(2 * time.Minute)}
	other := Entry{Scope: "b", PausedAt: epoch, ResumedAt: epoch.Add(3 * time.Minute)}
	live := Entry{Scope: "a", PausedAt: epoch.Add(4 * time.Minute)}

	tests := []struct {
		name      string
		record    Record
		slug      string
		want      Entry
		wantFound bool
	}{
		{"ALaterHubEntryCoversTheSlug", Record{Resumed: []Entry{own, hub}}, "a", hub, true},
		{"TheOrderOfTheEntriesDoesNotMatter", Record{Resumed: []Entry{hub, own}}, "a", hub, true},
		{"AnEntryOfAnotherSlugDoesNotCover", Record{Resumed: []Entry{own, other}}, "a", own, true},
		{"ALiveEntryHasNotResumed", Record{Live: []Entry{live}}, "a", Entry{}, false},
		{"AnEmptySlugIsCoveredByAHubEntryOnly", Record{Resumed: []Entry{own, hub}}, "", hub, true},
		{"AnEmptyRecordHoldsNone", Record{}, "a", Entry{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := tt.record.LatestResumed(tt.slug)
			if found != tt.wantFound || !got.ResumedAt.Equal(tt.want.ResumedAt) || got.Scope != tt.want.Scope {
				t.Errorf("LatestResumed(%q) = %+v, %v; want %+v, %v", tt.slug, got, found, tt.want, tt.wantFound)
			}
		})
	}
}

func TestCoverageOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := epoch.Add(time.Hour)
	live := Entry{Scope: "a", PausedAt: epoch}
	resumed := Entry{Scope: ScopeHub, PausedAt: epoch.Add(-3 * time.Hour), ResumedAt: epoch.Add(-2 * time.Hour)}
	elsewhere := Entry{Scope: "b", PausedAt: epoch, ResumedAt: epoch.Add(time.Minute)}
	record := Record{Live: []Entry{live}, Resumed: []Entry{resumed, elsewhere}}

	got := record.CoverageOf("a", now)
	if !got.Covered || got.Entry.Scope != "a" {
		t.Fatalf("coverage = %+v, want covered by a", got)
	}
	want := []Interval{{epoch, now}, {resumed.PausedAt, resumed.ResumedAt}}
	if len(got.Intervals) != len(want) || got.Intervals[0] != want[0] || got.Intervals[1] != want[1] {
		t.Fatalf("intervals = %+v, want %+v", got.Intervals, want)
	}

	resumedOnly := Record{Resumed: []Entry{resumed}}.CoverageOf("a", now)
	if resumedOnly.Covered || len(resumedOnly.Intervals) != 1 {
		t.Fatalf("resumed-only coverage = %+v, want uncovered with its one interval", resumedOnly)
	}

	if got.Held {
		t.Fatalf("coverage by an entry with no caller = %+v, want Held unset", got)
	}

	boltHold := Entry{Scope: "a", PausedAt: epoch, Caller: BoltHoldCaller, Machine: "m1"}
	for _, row := range []struct {
		name        string
		record      Record
		wantHeld    bool
		wantMachine string
	}{
		{"a live bolt-hold entry of the slug's scope", Record{Live: []Entry{boltHold}}, true, "m1"},
		{"a bolt-hold entry of another slug's scope", Record{Live: []Entry{{Scope: "b", PausedAt: epoch, Caller: BoltHoldCaller, Machine: "m1"}}}, false, ""},
		{"a resumed bolt-hold entry", Record{Resumed: []Entry{{Scope: "a", PausedAt: epoch, ResumedAt: epoch.Add(time.Minute), Caller: BoltHoldCaller, Machine: "m1"}}}, false, ""},
		{"a hub entry carrying the bolt-hold caller", Record{Live: []Entry{{Scope: ScopeHub, PausedAt: epoch, Caller: BoltHoldCaller, Machine: "m1"}}}, false, ""},
		{"an entry of the slug's scope with another caller", Record{Live: []Entry{{Scope: "a", PausedAt: epoch, Caller: "someone"}}}, false, ""},
	} {
		got := row.record.CoverageOf("a", now)
		if got.Held != row.wantHeld || got.HoldMachine != row.wantMachine {
			t.Errorf("%s: Held = %v, HoldMachine = %q, want %v, %q", row.name, got.Held, got.HoldMachine, row.wantHeld, row.wantMachine)
		}
	}

	resumedHold := func(scope string, minute int) Entry {
		return Entry{Scope: scope, PausedAt: epoch, ResumedAt: epoch.Add(time.Duration(minute) * time.Minute), HoldReason: "waits on review"}
	}
	for _, row := range []struct {
		name         string
		record       Record
		wantReason   string
		wantLiftedAt time.Time
	}{
		{"a live slug entry carrying a hold reason", Record{Live: []Entry{{Scope: "a", PausedAt: epoch, HoldReason: "waits on review"}}}, "waits on review", time.Time{}},
		{"a live slug entry with no hold reason", Record{Live: []Entry{{Scope: "a", PausedAt: epoch}}}, "", time.Time{}},
		{"a hold entry of another slug's scope", Record{Live: []Entry{{Scope: "b", PausedAt: epoch, HoldReason: "waits on review"}}}, "", time.Time{}},
		{"resumed hold entries read the latest resume", Record{Resumed: []Entry{resumedHold("a", 2), resumedHold("a", 1), resumedHold("b", 3)}}, "", epoch.Add(2 * time.Minute)},
		{"a resumed entry with no hold reason", Record{Resumed: []Entry{{Scope: "a", PausedAt: epoch, ResumedAt: epoch.Add(time.Minute)}}}, "", time.Time{}},
	} {
		got := row.record.CoverageOf("a", now)
		if got.HoldReason != row.wantReason || !got.HoldLiftedAt.Equal(row.wantLiftedAt) {
			t.Errorf("%s: HoldReason = %q, HoldLiftedAt = %v, want %q, %v", row.name, got.HoldReason, got.HoldLiftedAt, row.wantReason, row.wantLiftedAt)
		}
	}

	lymSet := Entry{Scope: "a", PausedAt: epoch, LymReason: "origin moved the run's branch"}
	for _, row := range []struct {
		name       string
		record     Record
		wantReason string
	}{
		{"a live slug entry lym set on its own", Record{Live: []Entry{lymSet}}, "origin moved the run's branch"},
		{"a lym-set entry a hold was placed over", Record{Live: []Entry{{Scope: "a", PausedAt: epoch, LymReason: "origin moved the run's branch", HoldReason: "waits on review"}}}, ""},
		{"a lym-set entry beside a hub pause someone chose", Record{Live: []Entry{lymSet, {Scope: ScopeHub, PausedAt: epoch.Add(time.Minute)}}}, ""},
		{"a live slug entry someone chose", Record{Live: []Entry{{Scope: "a", PausedAt: epoch}}}, ""},
		{"a resumed lym-set entry", Record{Resumed: []Entry{{Scope: "a", PausedAt: epoch, ResumedAt: epoch.Add(time.Minute), LymReason: "origin moved the run's branch"}}}, ""},
	} {
		if got := row.record.CoverageOf("a", now); got.LymReason != row.wantReason {
			t.Errorf("%s: LymReason = %q, want %q", row.name, got.LymReason, row.wantReason)
		}
	}
}

func TestReadCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), RecordFileName)
	if _, err := Update(path, epoch, func(r *Record) error {
		r.Live = append(r.Live, Entry{Scope: "a", PausedAt: epoch})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	covered, err := ReadCoverage(path, "a", epoch.Add(time.Minute))
	if err != nil || !covered.Covered {
		t.Fatalf("ReadCoverage(a) = %+v, %v; want covered", covered, err)
	}
	other, err := ReadCoverage(path, "b", epoch.Add(time.Minute))
	if err != nil || other.Covered {
		t.Fatalf("ReadCoverage(b) = %+v, %v; want uncovered", other, err)
	}
}

func TestExcluded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := func(minutes int) time.Time { return epoch.Add(time.Duration(minutes) * time.Minute) }

	tests := []struct {
		name      string
		intervals []Interval
		want      time.Duration
	}{
		{"none", nil, 0},
		{"disjoint intervals add", []Interval{{at(0), at(10)}, {at(20), at(30)}}, 20 * time.Minute},
		{"overlapping intervals count once", []Interval{{at(0), at(20)}, {at(10), at(30)}}, 30 * time.Minute},
		{"contained interval adds nothing", []Interval{{at(0), at(30)}, {at(10), at(20)}}, 30 * time.Minute},
		{"parts outside the window are clipped", []Interval{{at(-10), at(10)}, {at(50), at(70)}}, 20 * time.Minute},
		{"an interval wholly outside adds nothing", []Interval{{at(-20), at(-10)}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Excluded(tt.intervals, at(0), at(60)); got != tt.want {
				t.Fatalf("Excluded = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	pausedAt := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		entry Entry
		slug  string
		want  string
	}{
		{
			"hub entry",
			Entry{Scope: ScopeHub, PausedAt: pausedAt},
			"a",
			`pause: a hub-wide pause has held this run since 2026-01-10T12:00:00Z; way forward: run "lym tender resume", then retry`,
		},
		{
			"slug entry",
			Entry{Scope: "a", PausedAt: pausedAt},
			"a",
			`pause: the pause of a has held this run since 2026-01-10T12:00:00Z; way forward: run "lym tender resume a", then retry`,
		},
		{
			"bolt-hold entry names its machine and no resume",
			Entry{Scope: "a", PausedAt: pausedAt, Caller: BoltHoldCaller, Machine: "m1"},
			"a",
			"pause: an adopt on machine m1 holds this run since 2026-01-10T12:00:00Z; way forward: wait for that adopt's hold to clear, " +
				"which lifts this entry at the next tick of the worktree's dobby (with no dobby running, `lym beam start` starts one), " +
				"then retry; if machine m1 has stopped, ask the operator",
		},
		{
			"bolt-hold entry with no machine names another machine",
			Entry{Scope: "a", PausedAt: pausedAt, Caller: BoltHoldCaller},
			"a",
			"pause: an adopt on machine another machine holds this run since 2026-01-10T12:00:00Z; way forward: wait for that adopt's hold to clear, " +
				"which lifts this entry at the next tick of the worktree's dobby (with no dobby running, `lym beam start` starts one), " +
				"then retry; if machine another machine has stopped, ask the operator",
		},
		{
			"slug entry carrying a hold reason names it and the slug's resume",
			Entry{Scope: "a", PausedAt: pausedAt, Caller: "EXTERNAL", HoldReason: "waits on review"},
			"a",
			`pause: a hold of a has held this run since 2026-01-10T12:00:00Z: waits on review; way forward: run "lym tender resume a", then retry`,
		},
		{
			"bolt-hold entry carrying a hold reason names the resume only after the adopt's hold clears",
			Entry{Scope: "a", PausedAt: pausedAt, Caller: BoltHoldCaller, Machine: "m1", HoldReason: "waits on review"},
			"a",
			"pause: an adopt on machine m1 holds this run since 2026-01-10T12:00:00Z (held for: waits on review); way forward: wait for that adopt's hold to clear, " +
				`then run "lym tender resume a", then retry; if machine m1 has stopped, ask the operator`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CoveredError(tt.entry, tt.slug, "retry").Error(); got != tt.want {
				t.Fatalf("CoveredError = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClaimSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := Entry{Scope: ScopeHub, PausedAt: epoch, Caller: "EXTERNAL"}
	slugEntry := Entry{Scope: "alpha", PausedAt: epoch.Add(time.Minute), Caller: "EXTERNAL"}
	worker := Session{Strand: "w1", GUID: "g1", Slug: "alpha"}
	orch := Session{GUID: "s1", Orch: true}

	tests := []struct {
		name        string
		live        []Entry
		slug        string
		session     Session
		wantCovered bool
		wantScope   string
		wantLive    map[string][]Session
	}{
		{"an uncovered slug records nothing", []Entry{slugEntry}, "beta", worker, false, "", map[string][]Session{"alpha": nil}},
		{"a slug entry records the session in itself", []Entry{slugEntry}, "alpha", worker, true, "alpha", map[string][]Session{"alpha": {worker}}},
		{"a prime session is not covered by a slug entry", []Entry{slugEntry}, "", orch, false, "", map[string][]Session{"alpha": nil}},
		{"a prime session is recorded in the hub entry", []Entry{hub}, "", orch, true, ScopeHub, map[string][]Session{ScopeHub: {orch}}},
		{
			"a session another live entry owns is recorded nowhere again and that entry is answered",
			[]Entry{hub, {Scope: "alpha", PausedAt: epoch.Add(time.Minute), Sessions: []Session{worker}}},
			"alpha", worker, true, "alpha",
			map[string][]Session{ScopeHub: nil, "alpha": {worker}},
		},
		{
			"a session the covering entry holds stays one copy",
			[]Entry{{Scope: ScopeHub, PausedAt: epoch, Sessions: []Session{orch}}},
			"", orch, true, ScopeHub,
			map[string][]Session{ScopeHub: {orch}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), RecordFileName)
			if _, err := Update(path, epoch, func(r *Record) error {
				r.Live = append(r.Live, tt.live...)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			entry, covered, err := ClaimSession(path, tt.slug, tt.session, epoch)
			if err != nil {
				t.Fatalf("ClaimSession: %v", err)
			}
			if covered != tt.wantCovered || entry.Scope != tt.wantScope {
				t.Errorf("ClaimSession = scope %q, covered %v; want scope %q, covered %v", entry.Scope, covered, tt.wantScope, tt.wantCovered)
			}
			record, err := Read(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, live := range record.Live {
				if got := live.Sessions; !reflect.DeepEqual(got, tt.wantLive[live.Scope]) {
					t.Errorf("sessions of %q = %+v; want %+v", live.Scope, got, tt.wantLive[live.Scope])
				}
			}
		})
	}

	t.Run("an undecodable record is an error and stays as it was", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), RecordFileName)
		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ClaimSession(path, "alpha", worker, epoch); err == nil {
			t.Fatal("ClaimSession error = nil; want the decode error")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "{not json" {
			t.Errorf("record after the failed claim = %q, %v; want it untouched", data, err)
		}
	})
}
