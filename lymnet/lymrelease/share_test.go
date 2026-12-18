// share_test.go tests the copy of a machine's release into a directory every user of the machine reads.

package lymrelease_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestShareCopiesOnlyAHeldVerifiedReleaseForEveryUser(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// heldRelease returns a machine that signs releases and holds one of its lym, and that release.
	heldRelease := func(t *testing.T) (lymrelease.Machine, lymrelease.Signed, []byte) {
		t.Helper()
		lym := filepath.Join(t.TempDir(), "lym")
		if err := os.WriteFile(lym, []byte("released lym"), 0o700); err != nil {
			t.Fatal(err)
		}
		machine := netkit.Machine(t, lym)
		signer := netkit.Signer(1)
		netkit.OwnKey(t, machine, signer)
		ref, pluginTar := netkit.Plugin(t, "plugin")
		signed := netkit.Release(t, signer, 7, "commit", lym, ref, pluginTar)
		netkit.Hold(t, machine, signed, pluginTar)
		return machine, signed, pluginTar
	}
	readShared := func(t *testing.T, share, name string, mode os.FileMode) []byte {
		t.Helper()
		path := filepath.Join(share, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("mode of the shared %s = %v; want %v", name, info.Mode().Perm(), mode)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}

	t.Run("AHeldReleaseIsSharedOnceForEveryUserToRead", func(t *testing.T) {
		t.Parallel()
		machine, signed, pluginTar := heldRelease(t)
		share := t.TempDir()

		if shared, err := lymrelease.Share(machine, share); err != nil || !shared {
			t.Fatalf("Share() = %v, %v; want true, nil", shared, err)
		}
		if got := readShared(t, share, netdirs.ReleaseManifestFileName, 0o644); !bytes.Equal(got, signed.Manifest) {
			t.Errorf("shared manifest = %q; want %q", got, signed.Manifest)
		}
		if got := readShared(t, share, netdirs.ReleaseSignatureFileName, 0o644); !bytes.Equal(got, signed.Signature) {
			t.Errorf("shared signature = %q; want the release's", got)
		}
		if got := readShared(t, share, netdirs.ReleasePluginTarFileName, 0o644); !bytes.Equal(got, pluginTar) {
			t.Error("shared plugin tar differs from the release's")
		}
		if got := readShared(t, share, netdirs.ReleaseShareLymName, 0o755); string(got) != "released lym" {
			t.Errorf("shared lym = %q; want %q", got, "released lym")
		}

		lymPath := filepath.Join(share, netdirs.ReleaseShareLymName)
		before, err := os.Stat(lymPath)
		if err != nil {
			t.Fatal(err)
		}
		if shared, err := lymrelease.Share(machine, share); err != nil || !shared {
			t.Fatalf("second Share() = %v, %v; want true, nil", shared, err)
		}
		after, err := os.Stat(lymPath)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) {
			t.Error("the second Share() replaced the shared lym; want the share left as it was")
		}
	})

	tests := []struct {
		name string
		// unshare changes the machine or the share so that the machine shares nothing, and returns the share.
		unshare func(t *testing.T, machine lymrelease.Machine) string
	}{
		{"AHandDeployedLymIsNotTheReleasesSoNothingIsShared", func(t *testing.T, machine lymrelease.Machine) string {
			if err := os.WriteFile(machine.Lym, []byte("hand deployed lym"), 0o700); err != nil {
				t.Fatal(err)
			}
			return t.TempDir()
		}},
		{"AMachineThatTrustsAnotherKeySharesNothing", func(t *testing.T, machine lymrelease.Machine) string {
			netkit.Pin(t, machine, netkit.Signer(2))
			return t.TempDir()
		}},
		{"AMissingShareIsLeftMissing", func(t *testing.T, _ lymrelease.Machine) string {
			return filepath.Join(t.TempDir(), "missing")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine, _, _ := heldRelease(t)
			share := tt.unshare(t, machine)

			if shared, err := lymrelease.Share(machine, share); err != nil || shared {
				t.Errorf("Share() = %v, %v; want false, nil", shared, err)
			}
			entries, err := os.ReadDir(share)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("the share holds %d entries; want none", len(entries))
			}
		})
	}
}
