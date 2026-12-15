// headroom_test.go covers Headroom, one row per growth outcome against the headroom line.

package pattern

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHeadroom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	size := func(n int) []byte { return bytes.Repeat([]byte("x"), n) }
	finding := func(head, base, cut int) string {
		return fmt.Sprintf("overview grew to %d bytes from %d, past the %d-byte headroom line; cut %d bytes", head, base, HeadroomBytes, cut)
	}

	tests := []struct {
		name string
		base []byte
		head []byte
		// merged is the size merges of the parent left the overview at, 0 for none.
		merged int
		// wantMessage is the finding's exact message; empty means the row passes.
		wantMessage string
	}{
		{"grew from under the line to above it", size(HeadroomBytes - 100), size(HeadroomBytes + 50), 0, finding(HeadroomBytes+50, HeadroomBytes-100, 50)},
		{"grew from a base above the line", size(HeadroomBytes + 40), size(HeadroomBytes + 90), 0, finding(HeadroomBytes+90, HeadroomBytes+40, 50)},
		{"grew to exactly the line", size(HeadroomBytes - 100), size(HeadroomBytes), 0, ""},
		{"shrank while above the line", size(HeadroomBytes + 90), size(HeadroomBytes + 40), 0, ""},
		{"unchanged above the line", size(HeadroomBytes + 40), size(HeadroomBytes + 40), 0, ""},
		{"absent at the base and present above the line", nil, size(HeadroomBytes + 50), 0, finding(HeadroomBytes+50, 0, 50)},
		{"absent at the head", size(HeadroomBytes + 40), nil, 0, ""},
		{"a merge left it above the line", size(HeadroomBytes - 1), size(HeadroomBytes + 167), HeadroomBytes + 167, ""},
		{"grew past the size a merge left", size(HeadroomBytes - 1), size(HeadroomBytes + 187), HeadroomBytes + 167, finding(HeadroomBytes+187, HeadroomBytes-1, 20)},
		{"a merge left it under the line", size(HeadroomBytes - 100), size(HeadroomBytes + 50), HeadroomBytes - 50, finding(HeadroomBytes+50, HeadroomBytes-100, 50)},
		{"a merge left it past the hard cap", size(HeadroomBytes + 700), size(MaxOverviewBytes + 30), MaxOverviewBytes + 30, finding(MaxOverviewBytes+30, HeadroomBytes+700, 30)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := Headroom(tt.base, tt.head, tt.merged)
			if found != (tt.wantMessage != "") {
				t.Fatalf("Headroom found = %v (%+v), want %v", found, got, tt.wantMessage != "")
			}
			if !found {
				return
			}
			want := Finding{Kind: KindOverviewHeadroom, Subject: "PATTERN.md", Message: tt.wantMessage}
			if got != want {
				t.Errorf("Headroom = %+v, want %+v", got, want)
			}
		})
	}
}
