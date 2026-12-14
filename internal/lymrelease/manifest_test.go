// manifest_test.go tests signing and verifying a release manifest.

package lymrelease_test

import (
	"bytes"
	"crypto/ed25519"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSignAndVerify(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	random := rand.NewChaCha8([32]byte{1})
	public, private, err := ed25519.GenerateKey(random)
	if err != nil {
		t.Fatal(err)
	}
	otherPublic, _, err := ed25519.GenerateKey(random)
	if err != nil {
		t.Fatal(err)
	}
	manifest := lymrelease.Manifest{
		Commit:         "0123abc",
		Serial:         7,
		Platform:       lymrelease.ThisPlatform(),
		Plugin:         lymrelease.PluginRef{Marketplace: "market", Name: "plugin", Version: "1.2.3"},
		LymSHA256:      "1111",
		LymfarmSHA256:  "2222",
		PluginTreeHash: "3333",
	}
	signed, err := lymrelease.Sign(manifest, private)
	if err != nil {
		t.Fatal(err)
	}
	changed := signed
	changed.Manifest = bytes.Replace(signed.Manifest, []byte("1111"), []byte("9999"), 1)
	garbled := lymrelease.Signed{Manifest: []byte("{"), Signature: ed25519.Sign(private, []byte("{"))}

	tests := []struct {
		name     string
		signed   lymrelease.Signed
		trusted  ed25519.PublicKey
		platform string
		// wantCause is empty for a release that passes.
		wantCause string
	}{
		{"Passes", signed, public, lymrelease.ThisPlatform(), ""},
		{"HashChangedAfterSigning", changed, public, lymrelease.ThisPlatform(), "signature does not verify"},
		{"AnotherKey", signed, otherPublic, lymrelease.ThisPlatform(), "signature does not verify"},
		{"UndecodableManifest", garbled, public, lymrelease.ThisPlatform(), "decode release manifest"},
		{"AnotherPlatform", signed, public, "plan9/386", "built for platform"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := lymrelease.Verify(tt.signed, tt.trusted, tt.platform)
			if tt.wantCause != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantCause) {
					t.Errorf("Verify() error = %v; want cause %q", err, tt.wantCause)
				}
				return
			}
			if err != nil || got != manifest {
				t.Errorf("Verify() = %+v, %v; want %+v", got, err, manifest)
			}
		})
	}
}
