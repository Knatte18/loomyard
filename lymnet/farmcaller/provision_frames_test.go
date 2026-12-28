// provision_frames_test.go covers which toolchain distributions follow a held farm's provision.

package farmcaller

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestProvisionSendsEachToolchainDistributionTheFarmLacks(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	languages := netkit.ShippedFarmLanguages()
	goRoot, dotnetRoot := filepath.Join(t.TempDir(), "go"), filepath.Join(t.TempDir(), "dotnet")
	mustWrite(t, filepath.Join(goRoot, "bin", "go"))
	mustWrite(t, filepath.Join(dotnetRoot, "dotnet"))
	goToolchain, err := WithDigest(languages, farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}, goRoot)
	if err != nil {
		t.Fatal(err)
	}
	dotnetToolchain, err := WithDigest(languages, farmwire.Toolchain{Language: "dotnet", Version: "10.0.115"}, dotnetRoot)
	if err != nil {
		t.Fatal(err)
	}
	otherGo := goToolchain
	otherGo.Digest = strings.Repeat("0", 64)
	tests := []struct {
		name string
		held []farmwire.Toolchain
		// wantSends and wantSendsExtra are the Provision's fields;
		// wantEnds is how many distributions follow it.
		wantSends      bool
		wantSendsExtra []farmwire.Toolchain
		wantEnds       int
		// root and extraRoot are the two distributions, and wantExtras what the Provision names of the extra one.
		root       string
		extraRoot  string
		wantExtras []farmwire.Toolchain
	}{
		{"AFarmThatHoldsNeitherGetsBoth", nil, true, []farmwire.Toolchain{dotnetToolchain}, 2,
			goRoot, dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
		{"AFarmThatHoldsTheHubsGetsTheExtraAlone", []farmwire.Toolchain{goToolchain}, false, []farmwire.Toolchain{dotnetToolchain}, 1,
			goRoot, dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
		{"AFarmThatHoldsBothGetsNone", []farmwire.Toolchain{goToolchain, dotnetToolchain}, false, nil, 0,
			goRoot, dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
		{"AFarmThatHoldsAnotherDistributionOfTheVersionGetsTheHubs", []farmwire.Toolchain{otherGo, dotnetToolchain}, true, nil, 1,
			goRoot, dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
		{"AFarmThatHoldsTheVersionWithNoDigestGetsTheHubs", []farmwire.Toolchain{goToolchain.VersionOnly(), dotnetToolchain}, true, nil, 1,
			goRoot, dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
		{"AnExtraThatCannotBeReadIsLeftOutAndWithheld", nil, true, nil, 1,
			goRoot, filepath.Join(dotnetRoot, "absent"), nil},
		{"AFirstLanguageThatCannotBeReadIsNotSentAndWithheld", nil, false, []farmwire.Toolchain{dotnetToolchain}, 1,
			filepath.Join(goRoot, "absent"), dotnetRoot, []farmwire.Toolchain{dotnetToolchain}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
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
				Toolchain: goToolchain.VersionOnly(), Root: tt.root,
				Extras: []ExtraToolchain{{Toolchain: dotnetToolchain.VersionOnly(), Root: tt.extraRoot}},
			}, languages)
			link := farmlisten.NewHeldLink("septim", listenerEnd, func(bool, string) {})

			channel.Open(link, farmwire.Hello{Protocol: farmwire.ProtocolVersion, Toolchains: tt.held})
			listenerEnd.Close()

			got := <-done
			if got.provision.SendsToolchain != tt.wantSends {
				t.Errorf("Provision.SendsToolchain = %v; want %v", got.provision.SendsToolchain, tt.wantSends)
			}
			if !slices.Equal(got.provision.ExtraToolchains, tt.wantExtras) {
				t.Errorf("Provision.ExtraToolchains = %+v; want %+v", got.provision.ExtraToolchains, tt.wantExtras)
			}
			if withholds := link.Withholds(dotnetToolchain.VersionOnly()); withholds != (tt.wantExtras == nil) {
				t.Errorf("link.Withholds(the extra) = %t; want %t", withholds, tt.wantExtras == nil)
			}
			if withholds := link.Withholds(goToolchain.VersionOnly()); withholds != (tt.root != goRoot) {
				t.Errorf("link.Withholds(the hub's) = %t; want %t", withholds, tt.root != goRoot)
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
