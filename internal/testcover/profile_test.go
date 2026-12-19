package testcover_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testcover"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Block 1 is uncovered and block 2 lies in the nested package m/a/b, so the package's own covered blocks are 0 and 3.
	profile := "mode: set\n" +
		"m/a/x.go:1.1,2.2 1 1\n" +
		"m/a/x.go:3.1,4.2 2 0\n" +
		"m/a/b/y.go:5.1,6.2 1 3\n" +
		"m/a/x.go:7.1,8.2 1 1\n"
	got, err := testcover.ReadCoverage(strings.NewReader(profile), "m/a")
	if err != nil {
		t.Fatal(err)
	}
	want := testcover.Coverage{Module: testcover.BlockSet{0, 2, 3}, Package: testcover.BlockSet{0, 3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadCoverage(m/a) = %+v; want %+v, holding no uncovered block", got, want)
	}

	for _, malformed := range []string{"no-count-here", "m/a/x.go:1.1,2.2 1 x", "m/a/x.go:1.1 1 1", "x.go 1 1"} {
		if _, err := testcover.ReadCoverage(strings.NewReader("mode: set\n"+malformed+"\n"), "m/a"); err == nil {
			t.Errorf("ReadCoverage(%q) = nil error; want a malformed line error", malformed)
		}
	}
}
