// provision_frames_test.go covers which farms a held farm's provision is sent to, over an in-memory connection.

package farmlisten

import (
	"context"
	"crypto/rand"
	"net"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProvisionIsSentOnlyToAFarmOfThisProtocol(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		protocol int
		want     int
	}{
		{"AFarmOfThisProtocol", farmwire.ProtocolVersion, 1},
		{"AFarmOfAnEarlierProtocol", farmwire.ProtocolVersion - 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			token := make([]byte, 32)
			listenerRaw, farmRaw := net.Pipe()
			farmEnd := make(chan *farmwire.Conn, 1)
			go func() {
				conn, err := farmwire.Handshake(context.Background(), farmRaw, farmwire.RoleFarm, token, rand.Reader, farmwire.DefaultTiming())
				if err != nil {
					conn = nil
				}
				farmEnd <- conn
			}()
			listenerEnd, err := farmwire.Handshake(context.Background(), listenerRaw, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
			if err != nil {
				t.Fatal(err)
			}
			farm := <-farmEnd
			if farm == nil {
				t.Fatal("the farm's end of the connection did not handshake")
			}
			t.Cleanup(func() { farm.Close() })
			provisions := make(chan int, 1)
			go func() {
				sent := 0
				for {
					frame, err := farm.Receive()
					if err != nil {
						provisions <- sent
						return
					}
					if frame.Type == farmwire.FrameProvision {
						sent++
					}
				}
			}()
			h := newHub(Options{}, State{})
			held := &heldFarm{farm: Farm{Machine: "septim"}, conn: listenerEnd}

			h.provision(held, farmwire.Hello{Protocol: tt.protocol})
			listenerEnd.Close()

			if got := <-provisions; got != tt.want {
				t.Errorf("provision frames sent to a farm of protocol %d = %d; want %d", tt.protocol, got, tt.want)
			}
		})
	}
}
