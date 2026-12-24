// farmend.go plays a farm's end of a connection to a listener: the greeting and the frames a farm sends.

package farmkit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
)

// GreetAs connects to listener as a farm that holds Token and says hello.
// The returned connection is closed when the test ends.
func GreetAs(t testing.TB, listener FarmEnd, hello farmwire.Hello) *farmwire.Conn {
	t.Helper()
	raw, err := listener.ConnectFarm(context.Background(), Pairing(Token))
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
