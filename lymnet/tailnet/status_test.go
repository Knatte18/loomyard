package tailnet_test

import (
	"net/netip"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func addresses(texts ...string) []netip.Addr {
	result := make([]netip.Addr, len(texts))
	for i, text := range texts {
		result[i] = netip.MustParseAddr(text)
	}
	return result
}

func TestTailnetStatusHoldsDiscoveryToItsOwnUsersUntaggedPeers(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("ParsesTheRecording", func(t *testing.T) {
		t.Parallel()
		data, err := os.ReadFile("testdata/status.json")
		if err != nil {
			t.Fatal(err)
		}
		got, err := tailnet.Parse(data)
		if err != nil {
			t.Fatalf("Parse(recording) error: %v", err)
		}
		want := tailnet.Status{
			Self: tailnet.Node{
				Addresses: addresses("100.124.124.30", "fd7a:115c:a1e0::7746:7c1f"),
				UserID:    2208909951597634,
				Online:    true,
			},
			Peers: []tailnet.Node{{
				Addresses: addresses("100.106.191.82", "fd7a:115c:a1e0::b01:bfe9"),
				UserID:    2208909951597634,
				Online:    true,
			}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Parse(recording) = %+v; want %+v", got, want)
		}
	})

	t.Run("RefusesWhatIsNoJSONObject", func(t *testing.T) {
		t.Parallel()
		if _, err := tailnet.Parse([]byte("[1, 2]")); err == nil {
			t.Error("Parse(array) error = nil; want an error")
		}
	})

	self := tailnet.Node{Addresses: addresses("100.64.0.1"), UserID: 7, Online: true}
	peer := func(address string, userID int64, online bool, tags ...string) tailnet.Node {
		return tailnet.Node{Addresses: addresses(address), UserID: userID, Tags: tags, Online: online}
	}
	tests := []struct {
		name          string
		status        tailnet.Status
		asked         string
		wantDials     []netip.Addr
		wantAdmits    bool
		wantDiscovers bool
	}{
		{
			name:          "SameUserOnlinePeerIsDialledAndAdmitted",
			status:        tailnet.Status{Self: self, Peers: []tailnet.Node{peer("100.64.0.2", 7, true)}},
			asked:         "100.64.0.2",
			wantDials:     addresses("100.64.0.2"),
			wantAdmits:    true,
			wantDiscovers: true,
		},
		{
			name:          "OfflinePeerIsAdmittedAndNotDialled",
			status:        tailnet.Status{Self: self, Peers: []tailnet.Node{peer("100.64.0.2", 7, false)}},
			asked:         "100.64.0.2",
			wantAdmits:    true,
			wantDiscovers: true,
		},
		{
			name:          "PeerOfAnotherUserIsNeitherDialledNorAdmitted",
			status:        tailnet.Status{Self: self, Peers: []tailnet.Node{peer("100.64.0.2", 8, true)}},
			asked:         "100.64.0.2",
			wantDiscovers: true,
		},
		{
			name:          "TaggedPeerOfTheSameUserIsNeitherDialledNorAdmitted",
			status:        tailnet.Status{Self: self, Peers: []tailnet.Node{peer("100.64.0.2", 7, true, "tag:server")}},
			asked:         "100.64.0.2",
			wantDiscovers: true,
		},
		{
			name:          "AnAddressNoNodeListsIsNotAdmitted",
			status:        tailnet.Status{Self: self, Peers: []tailnet.Node{peer("100.64.0.2", 7, true)}},
			asked:         "100.64.0.9",
			wantDials:     addresses("100.64.0.2"),
			wantDiscovers: true,
		},
		{
			name: "DialsTheFirstIPv4AddressOfEachPeerInAddressOrder",
			status: tailnet.Status{Self: self, Peers: []tailnet.Node{
				{Addresses: addresses("fd7a::3", "100.64.0.5"), UserID: 7, Online: true},
				peer("100.64.0.3", 7, true),
			}},
			asked:         "fd7a::3",
			wantDials:     addresses("100.64.0.3", "100.64.0.5"),
			wantAdmits:    true,
			wantDiscovers: true,
		},
		{
			name:   "TaggedSelfDoesNotDiscover",
			status: tailnet.Status{Self: tailnet.Node{Addresses: addresses("100.64.0.1"), UserID: 7, Tags: []string{"tag:ci"}}},
			asked:  "100.64.0.2",
		},
		{
			name: "StatusWithNoUserIDAdmitsAndDialsNoPeer",
			status: tailnet.Status{
				Self:  tailnet.Node{Addresses: addresses("100.64.0.1"), Online: true},
				Peers: []tailnet.Node{peer("100.64.0.2", 0, true)},
			},
			asked: "100.64.0.2",
		},
		{
			name:   "SelfWithNoAddressDoesNotDiscover",
			status: tailnet.Status{Self: tailnet.Node{UserID: 7}},
			asked:  "100.64.0.2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.status.Discovers(); got != tt.wantDiscovers {
				t.Errorf("Discovers() = %v; want %v", got, tt.wantDiscovers)
			}
			if got := tt.status.Dials(); !reflect.DeepEqual(got, tt.wantDials) {
				t.Errorf("Dials() = %v; want %v", got, tt.wantDials)
			}
			if got := tt.status.Admits(netip.MustParseAddr(tt.asked)); got != tt.wantAdmits {
				t.Errorf("Admits(%s) = %v; want %v", tt.asked, got, tt.wantAdmits)
			}
		})
	}
}
