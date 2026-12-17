// provision_frames_test.go covers which toolchain distributions follow a held farm's provision.
// It reads them off an in-memory connection.

package farmcaller

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestProvisionSendsEachToolchainDistributionTheFarmLacks(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	goToolchain := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
	dotnetToolchain := farmwire.Toolchain{Language: "dotnet", Version: "10.0.115"}
	tests := []struct {
		name string
		held []farmwire.Toolchain
		// wantSends and wantSendsExtra are the Provision's fields; wantEnds is how many distributions follow it.
		wantSends      bool
		wantSendsExtra []farmwire.Toolchain
		wantEnds       int
	}{
		{"AFarmThatHoldsNeitherGetsBoth", nil, true, []farmwire.Toolchain{dotnetToolchain}, 2},
		{"AFarmThatHoldsTheHubsGetsTheExtraAlone", []farmwire.Toolchain{goToolchain}, false, []farmwire.Toolchain{dotnetToolchain}, 1},
		{"AFarmThatHoldsBothGetsNone", []farmwire.Toolchain{goToolchain, dotnetToolchain}, false, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			goRoot := filepath.Join(t.TempDir(), "go")
			mustWrite(t, filepath.Join(goRoot, "bin", "go"))
			dotnetRoot := filepath.Join(t.TempDir(), "dotnet")
			mustWrite(t, filepath.Join(dotnetRoot, "dotnet"))
			listenerEnd, farm := pipedFarm(t)
			type received struct {
				provision farmwire.Provision
				ends      int
			}
			done := make(chan received, 1)
			go func() {
				var got received
				for {
					frame, err := farm.Receive()
					if err != nil {
						done <- got
						return
					}
					switch frame.Type {
					case farmwire.FrameProvision:
						if err := json.Unmarshal(frame.Body, &got.provision); err != nil {
							t.Errorf("decode the provision: %v", err)
						}
					case farmwire.FrameToolchainEnd:
						got.ends++
					}
				}
			}()
			channel := ProvisionChannel(Provision{
				Toolchain: goToolchain, Root: goRoot,
				Extras: []ExtraToolchain{{Toolchain: dotnetToolchain, Root: dotnetRoot}},
			}, netkit.ShippedFarmLanguages())
			link := farmlisten.NewHeldLink("septim", listenerEnd, func(bool, string) {})

			channel.Open(link, farmwire.Hello{Protocol: farmwire.ProtocolVersion, Toolchains: tt.held})
			listenerEnd.Close()

			got := <-done
			if got.provision.SendsToolchain != tt.wantSends {
				t.Errorf("Provision.SendsToolchain = %v; want %v", got.provision.SendsToolchain, tt.wantSends)
			}
			if !reflect.DeepEqual(got.provision.ExtraToolchains, []farmwire.Toolchain{dotnetToolchain}) {
				t.Errorf("Provision.ExtraToolchains = %+v; want %+v", got.provision.ExtraToolchains, dotnetToolchain)
			}
			if !reflect.DeepEqual(got.provision.SendsExtraToolchains, tt.wantSendsExtra) {
				t.Errorf("Provision.SendsExtraToolchains = %+v; want %+v", got.provision.SendsExtraToolchains, tt.wantSendsExtra)
			}
			if got.ends != tt.wantEnds {
				t.Errorf("toolchain end frames = %d; want %d", got.ends, tt.wantEnds)
			}
		})
	}
}

// pipedFarm returns the listener's and the farm's ends of a handshaken in-memory connection.
// The farm's end is closed when the test ends.
func pipedFarm(t *testing.T) (listenerEnd, farm *farmwire.Conn) {
	t.Helper()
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
	farm = <-farmEnd
	if farm == nil {
		t.Fatal("the farm's end of the connection did not handshake")
	}
	t.Cleanup(func() { farm.Close() })
	return listenerEnd, farm
}

// mustWrite writes a small executable file at path, making its directory.
func mustWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
}
