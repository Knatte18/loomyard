// trust_test.go tests the trusted-key rule over the release key, the pin and the refused release.

package lymrelease_test

import (
	"bytes"
	"crypto/ed25519"
	"path/filepath"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTrusted(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize)).Public().(ed25519.PublicKey)

	// pinned names the key to pin; wantOwnKey says the trusted key is the machine's own.
	tests := []struct {
		name       string
		hasKey     bool
		pinned     ed25519.PublicKey
		pinOwn     bool
		wantLinked bool
		wantOwnKey bool
	}{
		{name: "NeitherKeyNorPin"},
		{name: "KeyAlone", hasKey: true, wantLinked: true, wantOwnKey: true},
		{name: "PinOfAnotherKeyBesideKey", hasKey: true, pinned: other, wantLinked: true},
		{name: "PinOfOwnKey", hasKey: true, pinOwn: true, wantLinked: true, wantOwnKey: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := tempDirs(t)
			var own ed25519.PublicKey
			if tt.hasKey {
				own = ensureKey(t, dirs)
			}
			pinned := tt.pinned
			if tt.pinOwn {
				pinned = own
			}
			if pinned != nil {
				if err := lymrelease.WritePin(dirs, lymrelease.Pin{Machine: "signer", PublicKey: pinned}); err != nil {
					t.Fatal(err)
				}
			}

			want := lymrelease.Trust{Key: pinned, Own: tt.wantOwnKey}
			if tt.wantOwnKey {
				want.Key = own
			}
			assertTrusted(t, dirs, want, tt.wantLinked)
		})
	}

	t.Run("PinChangeForgetsRefusal", func(t *testing.T) {
		t.Parallel()
		dirs := tempDirs(t)
		own := ensureKey(t, dirs)
		refusal := lymrelease.Refusal{Serial: 7, Cause: "probe failed"}
		if err := lymrelease.RecordRefused(dirs, refusal); err != nil {
			t.Fatal(err)
		}
		if got, found, err := lymrelease.ReadRefused(dirs); got != refusal || !found || err != nil {
			t.Errorf("ReadRefused() = %+v, %v, %v; want %+v, true, nil", got, found, err, refusal)
		}

		if err := lymrelease.WritePin(dirs, lymrelease.Pin{Machine: "signer", PublicKey: other}); err != nil {
			t.Fatal(err)
		}
		if got, found, err := lymrelease.ReadRefused(dirs); found || err != nil {
			t.Errorf("ReadRefused() after WritePin = %+v, %v, %v; want none", got, found, err)
		}

		if err := lymrelease.ClearPin(dirs); err != nil {
			t.Fatal(err)
		}
		assertTrusted(t, dirs, lymrelease.Trust{Key: own, Own: true}, true)
	})
}

// tempDirs returns release directories under a new temporary directory of t.
func tempDirs(t *testing.T) lymrelease.Dirs {
	t.Helper()
	state := t.TempDir()
	return lymrelease.Dirs{State: state, Credential: filepath.Join(state, "credentials")}
}

// ensureKey returns the public release key of dirs, which it creates when there is none.
func ensureKey(t *testing.T, dirs lymrelease.Dirs) ed25519.PublicKey {
	t.Helper()
	key, err := lymrelease.EnsureKey(dirs)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// assertTrusted checks that dirs trusts want, and that it is linked as wantLinked says.
func assertTrusted(t *testing.T, dirs lymrelease.Dirs, want lymrelease.Trust, wantLinked bool) {
	t.Helper()
	got, linked, err := lymrelease.Trusted(dirs)
	if err != nil || linked != wantLinked || got.Own != want.Own || !got.Key.Equal(want.Key) {
		t.Errorf("Trusted() = %+v, %v, %v; want %+v, %v, nil", got, linked, err, want, wantLinked)
	}
}
