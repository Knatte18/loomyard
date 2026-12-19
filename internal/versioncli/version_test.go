// version_test.go covers `lym version` through the command built over a fixed build and a temporary release directory.

package versioncli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// printedVersion is the result `lym version` prints under its envelope key.
type printedVersion struct {
	Build         string `json:"build"`
	VCSRevision   string `json:"vcs_revision"`
	VCSModified   bool   `json:"vcs_modified"`
	Channel       string `json:"channel"`
	ReleaseSerial uint64 `json:"release_serial"`
	ReleaseNote   string `json:"release_note"`
}

func TestVersionPrintsTheBuildAndTheHeldReleaseSerial(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	built := buildvcs.Identity{Revision: "0123456789abcdef0123", Modified: true}
	tests := []struct {
		name string
		// serial is the serial of the release the machine holds, 0 for none.
		serial uint64
		want   printedVersion
	}{
		{"AHeldRelease", 42, printedVersion{
			Build: "0123456789ab-modified", VCSRevision: built.Revision, VCSModified: true, Channel: "production", ReleaseSerial: 42,
		}},
		{"NoRelease", 0, printedVersion{
			Build: "0123456789ab-modified", VCSRevision: built.Revision, VCSModified: true, Channel: "production",
			ReleaseNote: "this machine holds no release",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releaseDir := t.TempDir()
			if tt.serial > 0 {
				lym := filepath.Join(t.TempDir(), "lym")
				if err := os.WriteFile(lym, []byte("lym"), 0o755); err != nil {
					t.Fatal(err)
				}
				ref, pluginTar := netkit.Plugin(t, "plugin")
				signed := netkit.Release(t, netkit.Signer(1), tt.serial, "abc", lym, ref, pluginTar)
				if err := lymrelease.WriteRelease(releaseDir, signed, bytes.NewReader(pluginTar)); err != nil {
					t.Fatal(err)
				}
			}
			d := deps{
				build:      func() buildvcs.Identity { return built },
				channel:    func() string { return "production" },
				releaseDir: func() (string, error) { return releaseDir, nil },
			}
			var out bytes.Buffer

			code := clihelp.Execute(newCommand(d), &out, nil)

			var envelope struct {
				Version printedVersion `json:"version"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || code != 0 {
				t.Fatalf("version exit = %d, output %q, error %v; want 0 with a JSON envelope", code, out.String(), err)
			}
			if diff := cmp.Diff(tt.want, envelope.Version); diff != "" {
				t.Errorf("version mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
