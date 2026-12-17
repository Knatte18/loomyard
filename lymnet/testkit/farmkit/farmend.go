// farmend.go plays a farm's end of a connection to a listener: the dial that greets it and the frames a farm sends.

package farmkit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
)

// GreetAs dials address as a farm that holds Token, says hello and reads the candidates the listener sends back.
// The returned connection is closed when the test ends.
func GreetAs(t testing.TB, address string, hello farmwire.Hello) *farmwire.Conn {
	t.Helper()
	raw, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := farmwire.Handshake(context.Background(), raw, farmwire.RoleFarm, Token, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.Send(FrameOf(farmwire.FrameHello, 0, hello)); err != nil {
		t.Fatal(err)
	}
	if frame, err := Receive(t, conn); err != nil || frame.Type != farmwire.FrameCandidates {
		t.Fatalf("first frame = %+v, %v; want the candidates", frame, err)
	}
	return conn
}

// FrameOf returns the frame of frameType for the run runID that carries value as JSON.
func FrameOf(frameType farmwire.FrameType, runID uint32, value any) farmwire.Frame {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return farmwire.Frame{Type: frameType, RunID: runID, Body: body}
}
