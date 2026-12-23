package tailnet_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// kindOf names the JSON kind of a decoded value.
func kindOf(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "bool"
	default:
		return "null"
	}
}

// requireNodeKinds fails t when node lacks a field the recorded node holds or holds it as another kind.
func requireNodeKinds(t *testing.T, where string, recorded, node map[string]any) {
	t.Helper()
	for _, field := range []string{"ID", "TailscaleIPs", "UserID", "Online"} {
		want, ok := recorded[field]
		if !ok {
			t.Fatalf("the recording's %s lacks %s", where, field)
		}
		got, ok := node[field]
		if !ok {
			t.Errorf("%s of the real status lacks %s", where, field)
			continue
		}
		if kindOf(got) != kindOf(want) {
			t.Errorf("%s.%s is a %s in the real status; the recording has a %s", where, field, kindOf(got), kindOf(want))
		}
	}
	// Tags is absent from an untagged node, so it is compared only where the real status carries it.
	if tags, ok := node["Tags"]; ok && kindOf(tags) != "array" && kindOf(tags) != "null" {
		t.Errorf("%s.Tags is a %s in the real status; want an array", where, kindOf(tags))
	}
}

func TestContract_TheRealTailscaleStatusCarriesTheFieldsDiscoveryReads(t *testing.T) {
	tiercheck.Require(t, 3)

	var recorded map[string]any
	data, err := os.ReadFile("testdata/status.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}

	status, err := tailnet.Read(t.Context())
	if errors.Is(err, tailnet.ErrNoTailscale) {
		t.Skip("the tailscale program is not installed")
	}
	if err != nil {
		t.Fatalf("Read() error: %v", err)
	}
	if len(status.Self.Addresses) == 0 {
		t.Fatal("Read() holds no address for self; the real status lacks Self.TailscaleIPs")
	}

	// Read returns the parsed form, so the raw kinds come from a second run of the same program.
	raw, err := spawn.Output(spawn.Command(t.Context(), "tailscale", "status", "--json"), "tailscale status contract")
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(raw, &actual); err != nil {
		t.Fatal(err)
	}
	requireNodeKinds(t, "Self", recorded["Self"].(map[string]any), actual["Self"].(map[string]any))

	var recordedPeer map[string]any
	for _, peer := range recorded["Peer"].(map[string]any) {
		recordedPeer = peer.(map[string]any)
	}
	peers, _ := actual["Peer"].(map[string]any)
	for key, peer := range peers {
		requireNodeKinds(t, "Peer "+key, recordedPeer, peer.(map[string]any))
	}
}
