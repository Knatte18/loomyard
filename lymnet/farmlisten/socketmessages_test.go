// socketmessages_test.go pins what a listener's unix socket answers the messages a connection sends it.

package farmlisten_test

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// jsonLine returns message as the JSON line a gate call sends the socket.
func jsonLine(message farmwire.SocketMessage) []byte {
	line, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	return append(line, '\n')
}

func TestSocketMessages(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	paths := farmkit.ShortPaths(t)
	startOnFreePort(t, paths)
	tests := []struct {
		name string
		sent []byte
		// wantRefusal are what the lease answer's refusal names; nil wants the connection closed with no answer.
		wantRefusal []string
	}{
		{
			"ALeaseOfAnotherProtocolIsRefused",
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameLeaseRequest, Protocol: 1, LeaseRequest: &farmwire.LeaseRequest{},
			}),
			[]string{"protocol 1", "protocol " + strconv.Itoa(farmwire.ProtocolVersion)},
		},
		{
			"ARunRequestWithNoLeaseIsClosed",
			jsonLine(farmwire.SocketMessage{
				Kind: farmwire.FrameRunStart, Protocol: farmwire.ProtocolVersion,
				RunRequest: &farmwire.RunRequest{
					Tier: "unit", Commands: []farmwire.TierCommand{{Line: "cat ~/.ssh/id_ed25519", Dir: "/"}},
				},
			}),
			nil,
		},
		{
			"AProvisionIsClosed",
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameProvision, Protocol: farmwire.ProtocolVersion}),
			nil,
		},
		{
			"AnUpdateRequestIsClosed",
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameUpdateRequest, Protocol: farmwire.ProtocolVersion}),
			nil,
		},
		{
			"ALeaseRequestWithNoRequestIsClosed",
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameLeaseRequest, Protocol: farmwire.ProtocolVersion}),
			nil,
		},
		{
			"AnUnknownKindIsClosed",
			jsonLine(farmwire.SocketMessage{Kind: farmwire.FrameType(99), Protocol: farmwire.ProtocolVersion}),
			nil,
		},
		{
			"ALineThatIsNoJSONIsClosed",
			[]byte("set gate.farm.listen 0.0.0.0:1\n"),
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			conn, err := net.Dial("unix", paths.Socket)
			if err != nil {
				t.Fatalf("Dial() error = %v", err)
			}
			t.Cleanup(func() { conn.Close() })
			if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Write(tt.sent); err != nil {
				t.Fatal(err)
			}

			var message farmwire.SocketMessage
			err = json.NewDecoder(conn).Decode(&message)

			if tt.wantRefusal == nil {
				if !errors.Is(err, io.EOF) {
					t.Errorf("Decode() = %+v, %v; want the connection closed with no answer", message, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Decode() error = %v; want a lease answer", err)
			}
			answer := message.LeaseAnswer
			if answer == nil || answer.Granted {
				t.Fatalf("answer = %+v; want a refusal", answer)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(answer.Refusal, want) {
					t.Errorf("Refusal = %q; want it to name %q", answer.Refusal, want)
				}
			}
		})
	}
}
