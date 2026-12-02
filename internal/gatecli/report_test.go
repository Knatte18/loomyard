// report_test.go covers `lym gate report`.
// It tests the grouping and totals of run records, the filters, the date refusal and the tolerant record reader.

package gatecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGateReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	records := []gateslot.RunRecord{
		{Slug: "s1", GateKey: "webster-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at.Add(2 * time.Second), WallSec: 10,
			Launches: []gateslot.PackageLaunch{{Package: "a", LaunchSeconds: 0.5, ElapsedSeconds: 2}, {Package: "b", LaunchSeconds: 0.5, ElapsedSeconds: 2}}},
		{Slug: "s1", GateKey: "webster-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at, Carried: true},
		{Slug: "s1", GateKey: "webster-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at, WallSec: 1, ReusedFrom: []string{"/runs/pass.log"}},
		{Slug: "s1", TierList: []int{0, 1}, ScopeForm: "all", Start: at, WallSec: 3},
		{Slug: "s2", GateKey: "finalize", TierList: []int{0}, ScopeForm: "all", WaitStart: at.Add(-time.Second), Start: at, WallSec: 5,
			BudgetNotices: []gateslot.BudgetNotice{{Package: "m/a", Kind: gateslot.BudgetNoticeDroppable, Seconds: 5, Host: "neve", BudgetSec: 300, Exempt: true}}},
		// The older record's time of m/a gives way to the newer one, and m/b's is the only one of it.
		{Slug: "s2", GateKey: "finalize", TierList: []int{0}, ScopeForm: "all", Start: at.Add(-72 * time.Hour), WallSec: 7,
			BudgetNotices: []gateslot.BudgetNotice{
				{Package: "m/a", Kind: gateslot.BudgetNoticeDroppable, Seconds: 9, Host: "neve", BudgetSec: 300, Exempt: true},
				{Package: "m/b", Kind: gateslot.BudgetNoticeDroppable, Seconds: 2, Host: "septim", BudgetSec: 120, Exempt: true},
				{Package: "m/c", Kind: gateslot.BudgetNoticeUntouched, Seconds: 90, Host: "neve", BudgetSec: 60},
			}},
		{Slug: "s3", GateKey: "batch", TierList: []int{0}, ScopeForm: "build", Build: true, WaitStart: at.Add(-time.Second), Start: at, WallSec: 4},
		// Abandoned records count only in their row's abandoned totals.
		{Slug: "s1", GateKey: "webster-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at.Add(3 * time.Second), WallSec: 6, Abandoned: true, CallID: "c2"},
		{Slug: "s3", GateKey: "batch", TierList: []int{0}, ScopeForm: "build", Build: true, WaitStart: at.Add(-time.Second), Start: at, WallSec: 2, Abandoned: true, CallID: "c3"},
		// One slug and key on two hosts, and a farm attempt with no verdict.
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", Start: at, WallSec: 2},
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", Start: at, WallSec: 3, Host: "septim"},
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", WaitStart: at.Add(-time.Second), Start: at, WallSec: 9, Host: "septim", Outcome: gateslot.OutcomeNoVerdict,
			Launches: []gateslot.PackageLaunch{{Package: "a", LaunchSeconds: 1, ElapsedSeconds: 1}}},
	}
	ptr := func(value float64) *float64 { return &value }
	type row struct {
		Slug          string   `json:"slug"`
		GateKey       string   `json:"gate_key"`
		Host          string   `json:"host"`
		NoVerdictRuns int      `json:"no_verdict_runs"`
		TierRuns      int      `json:"tier_runs"`
		Carried       int      `json:"carried"`
		PartlyCarried int      `json:"partly_carried"`
		WaitSeconds   float64  `json:"wait_seconds"`
		WallSeconds   float64  `json:"wall_seconds"`
		LaunchSeconds *float64 `json:"launch_seconds"`
		LaunchShare   *float64 `json:"launch_share"`
		BuildRuns     int      `json:"build_runs"`
		BuildSeconds  float64  `json:"build_seconds"`
		AbandonedRuns int      `json:"abandoned_runs"`
		AbandonedWait float64  `json:"abandoned_wait_seconds"`
		AbandonedWall float64  `json:"abandoned_wall_seconds"`
	}
	keyed := row{Slug: "s1", GateKey: "webster-fix", Host: "neve", TierRuns: 1, Carried: 1, PartlyCarried: 1, WaitSeconds: 2, WallSeconds: 11, LaunchSeconds: ptr(1), LaunchShare: ptr(0.25), AbandonedRuns: 1, AbandonedWait: 3, AbandonedWall: 6}
	unkeyed := row{Slug: "s1", GateKey: "tiers 0,1 all", Host: "neve", TierRuns: 1, WallSeconds: 3}
	finalize := row{Slug: "s2", GateKey: "finalize", Host: "neve", TierRuns: 2, WaitSeconds: 1, WallSeconds: 12}
	// An abandoned tier or build record counts in the abandoned totals alone, beside the finished records of its key.
	// A build record counts in build_runs and build_seconds alone.
	build := row{Slug: "s3", GateKey: "batch", Host: "neve", BuildRuns: 1, BuildSeconds: 4, AbandonedRuns: 1, AbandonedWait: 1, AbandonedWall: 2}
	// A record naming no host is the caller's, and a no-verdict record counts in no_verdict_runs alone.
	local := row{Slug: "s4", GateKey: "card", Host: "neve", TierRuns: 1, WallSeconds: 2}
	farm := row{Slug: "s4", GateKey: "card", Host: "septim", TierRuns: 1, WallSeconds: 3, NoVerdictRuns: 1}

	type droppable struct {
		Package   string  `json:"package"`
		BudgetSec int     `json:"budget_sec"`
		Seconds   float64 `json:"seconds"`
		Host      string  `json:"host"`
		Measured  string  `json:"measured"`
	}
	newestA := droppable{Package: "m/a", BudgetSec: 300, Seconds: 5, Host: "neve", Measured: "2026-10-20T12:00:00Z"}
	onlyB := droppable{Package: "m/b", BudgetSec: 120, Seconds: 2, Host: "septim", Measured: "2026-10-17T12:00:00Z"}

	tests := []struct {
		name          string
		slug          string
		since         time.Time
		want          []row
		wantDroppable []droppable
	}{
		{"every group in slug, key then host order", "", time.Time{}, []row{unkeyed, keyed, finalize, build, local, farm}, []droppable{newestA, onlyB}},
		{"a slug keeps only that slug's groups", "s2", time.Time{}, []row{finalize}, []droppable{newestA, onlyB}},
		{"a since drops a record started before it", "", at.Add(-24 * time.Hour), []row{unkeyed, keyed, {Slug: "s2", GateKey: "finalize", Host: "neve", TierRuns: 1, WaitSeconds: 1, WallSeconds: 5}, build, local, farm}, []droppable{newestA}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if code := runReport(&out, records, tt.slug, tt.since, "neve"); code != 0 {
				t.Fatalf("runReport() = %d, stdout %q; want 0", code, out.String())
			}
			var envelope struct {
				OK        bool        `json:"ok"`
				Rows      []row       `json:"rows"`
				Droppable []droppable `json:"droppable_exemptions"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("stdout %q is not a JSON envelope: %v", out.String(), err)
			}
			if !envelope.OK || !reflect.DeepEqual(envelope.Rows, tt.want) {
				t.Errorf("runReport() rows = %+v, ok %v; want %+v", envelope.Rows, envelope.OK, tt.want)
			}
			if !reflect.DeepEqual(envelope.Droppable, tt.wantDroppable) {
				t.Errorf("runReport() droppable_exemptions = %+v; want %+v", envelope.Droppable, tt.wantDroppable)
			}
		})
	}

	t.Run("a malformed --since is refused naming the expected form", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		if code := clihelp.Execute(Command(), &out, []string{"report", "--since", "24-10-2026"}); code != 1 || !strings.Contains(out.String(), "YYYY-MM-DD") || !strings.Contains(out.String(), "way forward") {
			t.Errorf("Execute(report --since 24-10-2026) = %d, stdout %q; want exit 1 naming YYYY-MM-DD and a way forward", code, out.String())
		}
	})

	t.Run("the reader returns no records for a missing directory and skips a file that does not decode", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got, err := gateslot.ReadRunRecords(filepath.Join(dir, "absent")); got != nil || err != nil {
			t.Errorf("ReadRunRecords(absent) = %v, %v; want no records and no error", got, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"slug":"s1","tier":0}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(`{not json`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := gateslot.ReadRunRecords(dir)
		if err != nil || len(got) != 1 || got[0].Slug != "s1" {
			t.Errorf("ReadRunRecords(dir) = %+v, %v; want the one decodable record", got, err)
		}
	})
}
