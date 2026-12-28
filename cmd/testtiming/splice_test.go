// splice_test.go tests splicing into an existing redundancy report, splitting the -pkg flag value,
// and deciding whether a run's targets cover the module.

package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// spliceFixtureSection returns the report of a measured package pkg with the given number of tests.
func spliceFixtureSection(pkg string, tests int) pkgReport {
	return pkgReport{pkg: pkg, tests: tests, wall: 1, serial: 1}
}

// spliceFixtureError returns the report of a package pkg whose coverage binary failed to build.
func spliceFixtureError(pkg string) pkgReport {
	return pkgReport{pkg: pkg, err: "coverage binary: build failed"}
}

// spliceMeasured returns the measured package for r, with its rendered section.
func spliceMeasured(r pkgReport) measuredPackage {
	return measuredPackage{pkg: r.pkg, section: renderPackage(r), failed: r.err != ""}
}

func TestSpliceReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const tags = "tier1,tier2"
	a, c, e := spliceFixtureSection("internal/a", 1), spliceFixtureSection("internal/c", 2), spliceFixtureSection("internal/e", 3)
	existing := renderReport(tags, []pkgReport{a, c, e})

	newC := spliceFixtureSection("internal/c", 9)
	newA := spliceFixtureSection("internal/a", 7)
	b := spliceFixtureSection("internal/b", 4)
	z := spliceFixtureSection("internal/z", 5)

	rows := []struct {
		name string
		// existing is the report spliced into, the one over a, c and e when empty.
		existing string
		tags     string
		measured []measuredPackage
		want     []pkgReport
		// wantErr is the way forward the refusal names.
		wantErr string
	}{
		{
			name:     "replaces the section of a measured package",
			tags:     tags,
			measured: []measuredPackage{spliceMeasured(newC)},
			want:     []pkgReport{a, newC, e},
		},
		{
			name:     "inserts a package with no section in import-path order",
			tags:     tags,
			measured: []measuredPackage{spliceMeasured(b), spliceMeasured(z)},
			want:     []pkgReport{a, b, c, e, z},
		},
		{
			name:     "removes the section of a package that lists no tests",
			tags:     tags,
			measured: []measuredPackage{{pkg: "internal/c", noTests: true}, {pkg: "internal/x", noTests: true}},
			want:     []pkgReport{a, e},
		},
		{
			name: "keeps the old section of a failed package and writes the others",
			tags: tags,
			measured: []measuredPackage{
				spliceMeasured(newA),
				spliceMeasured(spliceFixtureError("internal/c")),
				spliceMeasured(spliceFixtureError("internal/b")),
			},
			want: []pkgReport{newA, spliceFixtureError("internal/b"), c, e},
		},
		{
			name:     "refuses a different tag set",
			tags:     "tier1",
			measured: []measuredPackage{spliceMeasured(newC)},
			wantErr:  "rerun with -tags tier1,tier2",
		},
		{
			name:     "refuses a report whose tags name no tier",
			existing: renderReport("integration,tmux", []pkgReport{a, c, e}),
			tags:     tags,
			measured: []measuredPackage{spliceMeasured(newC)},
			wantErr:  "rerun without -pkg",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			report := existing
			if row.existing != "" {
				report = row.existing
			}
			got, err := spliceReport(report, row.tags, row.measured)
			if row.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), row.wantErr) || got != "" {
					t.Fatalf("spliceReport = (%q, %v), want an error holding %q and no text", got, err, row.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("spliceReport: %v", err)
			}
			if want := renderReport(tags, row.want); got != want {
				t.Errorf("spliced report differs:\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
		})
	}
}

func TestSpliceReportRefreshesStaleHeader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const tags = "integration,tmux"
	a, b := spliceFixtureSection("internal/a", 1), spliceFixtureSection("internal/b", 2)
	stale := strings.Replace(renderReport(tags, []pkgReport{a}), "# Test redundancy\n", "# Test redundancy\n\nJudged over the whole module.\n", 1)

	got, err := spliceReport(stale, tags, []measuredPackage{spliceMeasured(b)})
	if err != nil {
		t.Fatalf("spliceReport: %v", err)
	}
	if want := renderReport(tags, []pkgReport{a, b}); got != want {
		t.Errorf("spliced report differs:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestSpliceReportRejectsReportWithoutTagsHeader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if got, err := spliceReport("# Test redundancy\n", "integration", nil); err == nil || got != "" {
		t.Fatalf("spliceReport = (%q, %v), want an error and no text", got, err)
	}
}

func TestSplitPatterns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		flag string
		want []string
	}{
		{"./...", []string{"./..."}},
		{"./internal/a,./internal/b", []string{"./internal/a", "./internal/b"}},
		{" ./internal/a , ,./internal/b,", []string{"./internal/a", "./internal/b"}},
		{"", nil},
	}
	for _, row := range rows {
		if got := splitPatterns(row.flag); !reflect.DeepEqual(got, row.want) {
			t.Errorf("splitPatterns(%q) = %q, want %q", row.flag, got, row.want)
		}
	}
}

func TestCoversModule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	layout := moduleLayout{dirs: map[string]string{"m/a": "a", "m/b": "b"}}
	rows := []struct {
		targets []string
		want    bool
	}{
		{[]string{"m/a", "m/b"}, true},
		{[]string{"m/a"}, false},
		{[]string{"m/a", "m/c"}, false},
	}
	for _, row := range rows {
		if got := coversModule(layout, row.targets); got != row.want {
			t.Errorf("coversModule(%s) = %v, want %v", strings.Join(row.targets, ","), got, row.want)
		}
	}
}
