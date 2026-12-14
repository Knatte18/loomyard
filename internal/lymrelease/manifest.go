// manifest.go defines the release manifest and signs and verifies it.

package lymrelease

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
)

// PluginRef identifies the plugin a release carries.
type PluginRef struct {
	Marketplace string `json:"marketplace"`
	Name        string `json:"name"`
	Version     string `json:"version"`
}

// Manifest states what a release holds.
type Manifest struct {
	Commit string `json:"commit"`
	// Serial orders releases, a higher one being newer.
	Serial uint64 `json:"serial"`
	// Platform is the GOOS/GOARCH the binaries are built for.
	Platform string    `json:"platform"`
	Plugin   PluginRef `json:"plugin"`
	// LymSHA256 and LymfarmSHA256 are the binaries' SHA-256 in hex.
	LymSHA256     string `json:"lym_sha256"`
	LymfarmSHA256 string `json:"lymfarm_sha256"`
	// PluginTreeHash covers the plugin's tracked files: their paths, git modes and contents.
	PluginTreeHash string `json:"plugin_tree_hash"`
}

// Signed is a manifest's encoded bytes with the signature over exactly those bytes.
// A carrier passes both on unchanged.
type Signed struct {
	Manifest  []byte
	Signature []byte
}

// ThisPlatform returns the running binary's platform in the form a manifest names it.
func ThisPlatform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// Sign encodes manifest as JSON and signs the bytes with key.
func Sign(manifest Manifest, key ed25519.PrivateKey) (Signed, error) {
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return Signed{}, fmt.Errorf("encode release manifest: %w", err)
	}
	return Signed{Manifest: encoded, Signature: ed25519.Sign(key, encoded)}, nil
}

// Verify returns the manifest of signed when trusted signed it and it is built for platform.
// It refuses a signature that does not verify, a manifest that does not decode and another platform.
func Verify(signed Signed, trusted ed25519.PublicKey, platform string) (Manifest, error) {
	if !ed25519.Verify(trusted, signed.Manifest, signed.Signature) {
		return Manifest{}, errors.New("release signature does not verify against the trusted key")
	}
	var manifest Manifest
	if err := json.Unmarshal(signed.Manifest, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode release manifest: %w", err)
	}
	if manifest.Platform != platform {
		return Manifest{}, fmt.Errorf("release is built for platform %q, not %q", manifest.Platform, platform)
	}
	return manifest, nil
}
