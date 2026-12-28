package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const testPkgPrefix = "github.com/Knatte18/loomyard/"

func TestParseLineAggregatesPerPackage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stream := strings.Join([]string{
		`{"Action":"pass","Package":"` + testPkgPrefix + `a","Test":"TestOne","Elapsed":0.5}`,
		`{"Action":"pass","Package":"` + testPkgPrefix + `a","Test":"TestOne/sub","Elapsed":0.4}`,
		`{"Action":"skip","Package":"` + testPkgPrefix + `a","Test":"TestTwo","Elapsed":0}`,
		`{"Action":"fail","Package":"` + testPkgPrefix + `a","Test":"TestThree","Elapsed":1.25}`,
		`{"Action":"output","Package":"` + testPkgPrefix + `a","Test":"TestThree","Output":"boom\n"}`,
		`{"Action":"fail","Package":"` + testPkgPrefix + `a","Elapsed":2}`,
		`{"Action":"output","Package":"` + testPkgPrefix + `b","Output":"?   \tb\t[no test files]\n"}`,
		`{"Action":"skip","Package":"` + testPkgPrefix + `b","Elapsed":0}`,
		`not json`,
	}, "\n")

	pkgs := map[string]*pkgResult{}
	var tests []testResult
	for _, line := range strings.Split(stream, "\n") {
		parseLine([]byte(line), pkgs, &tests)
	}

	rows := []struct {
		pkg     string
		count   int
		serial  float64
		elapsed float64
		action  string
		noTests bool
	}{
		{testPkgPrefix + "a", 3, 1.75, 2, "fail", false},
		{testPkgPrefix + "b", 0, 0, 0, "skip", true},
	}
	for _, want := range rows {
		got := pkgs[want.pkg]
		if got == nil {
			t.Fatalf("package %s missing", want.pkg)
		}
		if got.tests != want.count || got.serial != want.serial || got.elapsed != want.elapsed ||
			got.action != want.action || got.noTests != want.noTests {
			t.Errorf("%s = {tests:%d serial:%v elapsed:%v action:%s noTests:%v}, want %+v",
				want.pkg, got.tests, got.serial, got.elapsed, got.action, got.noTests, want)
		}
	}
	if len(tests) != 3 {
		t.Errorf("top-level tests kept = %d, want 3", len(tests))
	}
}

func TestRedundancyTags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name    string
		full    bool
		tags    string
		want    string
		wantErr string
	}{
		{name: "default is every tier but tier3", want: "tier0,tier1,tier2"},
		{name: "full", full: true, want: "tier1"},
		{name: "explicit", tags: "tier2", want: "tier2"},
		{name: "both", full: true, tags: "tier2", wantErr: "-full and -tags"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got, err := redundancyTags(row.full, row.tags)
			if row.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), row.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, row.wantErr)
				}
				return
			}
			if err != nil || got != row.want {
				t.Fatalf("redundancyTags = %q, %v; want %q", got, err, row.want)
			}
		})
	}
}

func TestTierSelection(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name    string
		tags    string
		want    string
		wantErr bool
	}{
		{name: "offline tier", tags: "tier0", want: "0"},
		{name: "one tier", tags: "tier2", want: "2"},
		{name: "a range", tags: "tier0,tier1,tier2", want: "0-2"},
		{name: "unordered with a platform tag", tags: "tier2,linux,tier1", want: "1-2"},
		{name: "no tier tag", tags: "linux", wantErr: true},
		{name: "retired tier names", tags: "integration,tmux", wantErr: true},
		{name: "a gap", tags: "tier0,tier2", wantErr: true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got, err := tierSelection(row.tags)
			if (err != nil) != row.wantErr {
				t.Fatalf("tierSelection(%q) error = %v; want error %v", row.tags, err, row.wantErr)
			}
			if got != row.want {
				t.Errorf("tierSelection(%q) = %q; want %q", row.tags, got, row.want)
			}
		})
	}
}

// TestExportTierSelection sets LYM_TEST_TIER, a process-global variable, so it does not run in parallel.
func TestExportTierSelection(t *testing.T) {
	tiergate.Require(t, 0)

	rows := []struct {
		name    string
		tags    string
		want    string
		wantErr bool
	}{
		{name: "two tiers", tags: "tier1,tier2", want: "1-2"},
		{name: "no tags", tags: "", want: "0"},
		{name: "a gap sets nothing", tags: "tier0,tier2", want: "", wantErr: true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Setenv(tierSelectorEnv, "")
			err := exportTierSelection(row.tags)
			if (err != nil) != row.wantErr {
				t.Fatalf("exportTierSelection(%q) error = %v; want error %v", row.tags, err, row.wantErr)
			}
			if got := os.Getenv(tierSelectorEnv); got != row.want {
				t.Errorf("%s after exportTierSelection(%q) = %q; want %q", tierSelectorEnv, row.tags, got, row.want)
			}
		})
	}
}

func TestModeConflict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name       string
		redundancy bool
		resources  bool
		wantErr    string
	}{
		{name: "neither"},
		{name: "redundancy alone", redundancy: true},
		{name: "resources alone", resources: true},
		{name: "both", redundancy: true, resources: true, wantErr: "-resources and -redundancy"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			err := modeConflict(row.redundancy, row.resources)
			if row.wantErr == "" {
				if err != nil {
					t.Fatalf("modeConflict = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), row.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, row.wantErr)
			}
		})
	}
}

func TestResolveTags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name    string
		full    bool
		tags    string
		want    string
		wantErr string
	}{
		{name: "neither", want: ""},
		{name: "full", full: true, want: "tier1"},
		{name: "tags", tags: "tier1,tier2", want: "tier1,tier2"},
		{name: "both", full: true, tags: "tier2", wantErr: "-full means -tags tier1"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveTags(row.full, row.tags)
			if row.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), row.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, row.wantErr)
				}
				return
			}
			if err != nil || got != row.want {
				t.Fatalf("resolveTags = %q, %v; want %q", got, err, row.want)
			}
		})
	}
}
