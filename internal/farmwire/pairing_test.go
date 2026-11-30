// pairing_test.go covers the pairing parser and the field names of the frozen messages.

package farmwire_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// validPairing returns a pairing the parser accepts.
func validPairing() farmwire.Pairing {
	return farmwire.Pairing{
		Hub:              "ly",
		Token:            strings.Repeat("0a", 32),
		SHA256:           strings.Repeat("b1", 32),
		HandshakeVersion: farmwire.HandshakeVersion,
		InstallDir:       "/var/lib/lymfarm",
		Candidates:       []string{"192.0.2.1:7000"},
	}
}

//lym:seam internal/farmwire#Pairing
//lym:seam internal/farmwire#Hello
//lym:seam internal/farmwire#Candidates
//lym:seam internal/farmwire#UpdateRequest
//lym:seam internal/farmwire#UpdateChunk
//lym:seam internal/farmwire#Handoff
func TestDecodePairing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		change func(*farmwire.Pairing)
		// wantField is the field the refusal names; empty means the pairing decodes.
		wantField string
	}{
		{name: "Valid", change: func(*farmwire.Pairing) {}},
		{name: "ANewerHandshakeVersionDecodes", change: func(p *farmwire.Pairing) { p.HandshakeVersion = farmwire.HandshakeVersion + 1 }},
		{name: "NoVersion", change: func(p *farmwire.Pairing) { p.HandshakeVersion = 0 }, wantField: "handshake_version"},
		{name: "NegativeVersion", change: func(p *farmwire.Pairing) { p.HandshakeVersion = -1 }, wantField: "handshake_version"},
		{name: "ShortToken", change: func(p *farmwire.Pairing) { p.Token = "0a" }, wantField: "token"},
		{name: "TokenNotHex", change: func(p *farmwire.Pairing) { p.Token = strings.Repeat("zz", 32) }, wantField: "token"},
		{name: "ShortSHA256", change: func(p *farmwire.Pairing) { p.SHA256 = "b1" }, wantField: "sha256"},
		{name: "EmptyHub", change: func(p *farmwire.Pairing) { p.Hub = "" }, wantField: "hub"},
		{name: "EmptyInstallDir", change: func(p *farmwire.Pairing) { p.InstallDir = "" }, wantField: "install_dir"},
		{name: "RelativeInstallDir", change: func(p *farmwire.Pairing) { p.InstallDir = "lymfarm" }, wantField: "install_dir"},
		{name: "NoCandidates", change: func(p *farmwire.Pairing) { p.Candidates = nil }, wantField: "candidates"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pairing := validPairing()
			tt.change(&pairing)
			encoded, err := json.Marshal(pairing)
			if err != nil {
				t.Fatal(err)
			}

			got, err := farmwire.DecodePairing(strings.NewReader(string(encoded)))

			if tt.wantField == "" {
				if err != nil || !reflect.DeepEqual(got, pairing) {
					t.Errorf("DecodePairing(%s) = %+v, %v; want %+v", encoded, got, err, pairing)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "field "+tt.wantField+" ") {
				t.Errorf("DecodePairing(%s) error = %v; want a refusal naming %s", encoded, err, tt.wantField)
			}
		})
	}

	// Both ends of a connection may be different builds, so each frame type's number is fixed.
	t.Run("FrameTypeValues", func(t *testing.T) {
		t.Parallel()
		got := []farmwire.FrameType{
			farmwire.FrameHello, farmwire.FrameCandidates, farmwire.FrameHeartbeat, farmwire.FrameUpdateRequest,
			farmwire.FrameUpdateChunk, farmwire.FrameRunData, farmwire.FrameRunEnd,
		}
		if want := []farmwire.FrameType{1, 2, 3, 4, 5, 6, 7}; !slices.Equal(got, want) {
			t.Errorf("frame type values = %v; want %v", got, want)
		}
	})

	// A later build reads these names, so each message's set is fixed.
	t.Run("FieldNames", func(t *testing.T) {
		t.Parallel()
		for _, row := range []struct {
			message any
			want    []string
		}{
			{farmwire.Pairing{}, []string{"hub", "token", "sha256", "handshake_version", "install_dir", "candidates"}},
			{farmwire.Hello{}, []string{"build_id", "protocol_version", "slots", "machine"}},
			{farmwire.Candidates{}, []string{"addresses"}},
			{farmwire.UpdateRequest{}, []string{"sha256"}},
			{farmwire.UpdateChunk{}, []string{"offset", "data", "last"}},
			{farmwire.Handoff{}, []string{"handshake_version", "pairing"}},
		} {
			shape := reflect.TypeOf(row.message)
			var names []string
			for i := range shape.NumField() {
				names = append(names, shape.Field(i).Tag.Get("json"))
			}
			if !slices.Equal(names, row.want) {
				t.Errorf("%s JSON field names = %q; want %q", shape.Name(), names, row.want)
			}
		}
	})
}
