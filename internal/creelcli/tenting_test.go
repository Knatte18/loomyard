// tenting_test.go covers the hub's Tenting seam where it needs no hub.
// It covers how the seam pairs the reed server's live panes with the strand identity records.

package creelcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTentingSeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("PlacedPanesPairsARecordWithTheLivePaneOfItsIDAndPID", func(t *testing.T) {
		t.Parallel()
		bindings := []reedengine.PaneBinding{{PaneID: "%1", PanePID: 100}, {PaneID: "%2", PanePID: 200}}
		records := []reedengine.StrandIdentity{
			{Name: "repo:alpha:driver", Binding: &reedengine.PaneBinding{PaneID: "%1", PanePID: 100}},
			{Name: "repo:orch", Binding: &reedengine.PaneBinding{PaneID: "%2", PanePID: 999}},
			{Name: "repo:beta:driver", Binding: &reedengine.PaneBinding{PaneID: "%3", PanePID: 200}},
			{Name: "repo:held:driver"},
		}
		got := placedPanes(bindings, records)
		want := []creelengine.PlacedPane{{PID: 100, Strand: "repo:alpha:driver"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("placedPanes() = %+v; want %+v", got, want)
		}
	})
}
