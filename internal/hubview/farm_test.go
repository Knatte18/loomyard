// farm_test.go covers what the farm panel shows of this machine's farm machines and of the hub's farm listener.

package hubview

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmPanel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	septim := FarmMachineRow{Name: "septim-2222", SSHAddress: "septim:2222", Paired: true}
	neve := FarmMachineRow{Name: "neve-2222", SSHAddress: "neve:2222"}
	unread := FarmMachineRow{Name: "octavia-2222", SSHAddress: "octavia:2222", RecordCause: "bad json"}
	pairNeve := "<b>neve-2222</b> not paired with this hub; way forward: run <code>lym gate farm pair --ssh ssh://" +
		lymdirs.FarmUserName + "@neve:2222</code>"
	tests := []struct {
		name    string
		facts   FarmFacts
		readErr error
		want    []string
		notWant []string
	}{
		{
			// The hub's path holds no farm listener, as one holds before the hub's first gate call.
			"PairedHubWithNoListenerIsIdle",
			FarmFacts{Enabled: true, Machines: []FarmMachineRow{neve, unread, septim}},
			nil,
			[]string{
				"farm <b>idle</b>", "the hub's next <code>lym gate test</code> starts it",
				"<b>septim-2222</b> not throttled", pairNeve,
				`<b>octavia-2222</b> <span class="cause">its record cannot be read: bad json</span>`,
			},
			[]string{"farm <b>down</b>", "No farm machine", "octavia-2222</b> not paired"},
		},
		{
			"HubPairedWithNoMachineListsThemWithThePairCommand",
			FarmFacts{Enabled: true, Machines: []FarmMachineRow{neve}},
			nil,
			[]string{pairNeve},
			[]string{"farm switch", "No farm machine"},
		},
		{
			"AMachineWithPeersAndNoFarmMachineListsThePeers",
			FarmFacts{PeersCause: "bad json", Slots: 3, Peers: []FarmPeerRow{
				{Name: "osl46", Serves: "farms for this machine as its own user", RunsHere: true},
				{Name: "octavia", Serves: "does not farm for this machine"},
			}},
			nil,
			[]string{
				"No farm machine", "peers cannot be read: bad json",
				"<b>osl46</b> peer · farms for this machine as its own user · this machine farms for it</li>",
				"<b>octavia</b> peer · does not farm for this machine · this machine does not farm for it</li>",
				"peers share 3 slots</p>",
			},
			[]string{"farm switch"},
		},
		{
			"AFarmThatDoesNotReadStillListsThePeers",
			FarmFacts{Peers: []FarmPeerRow{{Name: "osl46", Serves: "serves no peer"}}},
			errors.New("read the gate config: bad yaml"),
			[]string{"the farm of this hub cannot be read: read the gate config: bad yaml", "<b>osl46</b> peer · serves no peer ·"},
			[]string{"farm switch"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := Hub{Shortname: "aa", Path: t.TempDir(), ReadFarm: func() (FarmFacts, error) { return tt.facts, tt.readErr }}
			var page strings.Builder
			request := PanelRequest{Hub: hub, Hubs: []Hub{hub}, Layout: "now", Size: Size{Width: 4, Height: 3}, Now: time.Now()}
			if err := (farmPanel{}).Render(&page, request); err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(page.String(), want) {
					t.Errorf("Render() = %s; want it to hold %q", page.String(), want)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(page.String(), notWant) {
					t.Errorf("Render() = %s; want it without %q", page.String(), notWant)
				}
			}
		})
	}
}
