// types_test.go pins the on-disk contract of Display's JSON keys:
// a record still carrying the retired fixedRows, shrinkWhenWaitingOnChild and size keys decodes with all ignored,
// and the retired below-parent and top anchors decode as own-window.

package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDisplayDecodesRetiredKeysIgnored(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    Display
		wantErr bool
	}{
		{"FixedRowsAndShrink", `{"anchor":"below-parent","focus":true,"shrinkWhenWaitingOnChild":true,"fixedRows":3}`, Display{Anchor: AnchorOwnWindow, Focus: true}, false},
		{"ContentSize", `{"anchor":"below-parent","focus":true,"size":{"kind":"content","shareNum":1,"shareDen":3,"minRows":3}}`, Display{Anchor: AnchorOwnWindow, Focus: true}, false},
		{"SharingSize", `{"anchor":"below-parent","focus":true,"size":{"kind":"sharing"}}`, Display{Anchor: AnchorOwnWindow, Focus: true}, false},
		{"RetiredTopReadsAsOwnWindow", `{"anchor":"top","focus":true}`, Display{Anchor: AnchorOwnWindow, Focus: true}, false},
		{"HiddenIsKeptAsWritten", `{"anchor":"hidden","focus":false}`, Display{Anchor: AnchorHidden}, false},
		{"OverviewWithNoOrderKeyReadsKeyZero", `{"anchor":"overview","focus":false,"title":"beam: x"}`, Display{Anchor: AnchorOverview, Title: "beam: x"}, false},
		{"NonStringAnchorIsADecodeError", `{"anchor":1,"focus":true}`, Display{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var d Display
			err := json.Unmarshal([]byte(tt.raw), &d)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Unmarshal(%s) = %+v, want a decode error", tt.raw, d)
				}
				return
			}
			if err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if d != tt.want {
				t.Errorf("decoded Display = %+v, want %+v", d, tt.want)
			}
		})
	}
}

func TestDisplayMarshalsWithoutRetiredKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	raw, err := json.Marshal(Display{Anchor: AnchorOwnWindow, Focus: true})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"anchor":"own-window"`) {
		t.Errorf("marshalled Display %s does not spell its anchor own-window", raw)
	}
	for _, key := range []string{"fixedRows", "shrinkWhenWaitingOnChild", "size"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("marshalled Display %s still carries the retired key %q", raw, key)
		}
	}

	if strings.Contains(string(raw), "keepViewer") {
		t.Errorf("marshalled Display %s carries a keepViewer key for a false KeepViewer", raw)
	}

	if strings.Contains(string(raw), `"order"`) {
		t.Errorf("marshalled Display %s carries an order key for a zero Order", raw)
	}

	for _, want := range []Display{
		{Anchor: AnchorOwnWindow, KeepViewer: true},
		{Anchor: AnchorOverview, Title: "pawl", Order: 1},
	} {
		raw, err = json.Marshal(want)
		if err != nil {
			t.Fatalf("Marshal Display %+v: %v", want, err)
		}
		var got Display
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("Unmarshal %s: %v", raw, err)
		}
		if got != want {
			t.Errorf("Display round-tripped through %s as %+v, want %+v", raw, got, want)
		}
	}
}
