// install_test.go tests the decision on an offered release and its install, over a fake probe.

package lymrelease_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	offeredSerial = 100
	offeredCommit = "c0ffee"
)

// offer is a receiving machine holding old files, and a release offered to it by the machine it pins.
type offer struct {
	machine  lymrelease.Machine
	manifest lymrelease.Manifest
	signer   ed25519.PrivateKey
	signed   lymrelease.Signed
	parts    lymrelease.Parts
	archive  []byte
	// probes counts the calls of the fake probe, which answers probeCommit and probeErr.
	probes      int
	probeCommit string
	probeErr    error
}

// newOffer returns an offer of a release that its machine is to install.
func newOffer(t *testing.T) *offer {
	t.Helper()
	archive, hashed := pluginTar(t)
	bin, home, spool, temp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	o := &offer{
		signer:      ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, ed25519.SeedSize)),
		parts:       lymrelease.Parts{Lym: filepath.Join(spool, "lym"), Plugin: filepath.Join(spool, "plugin.tar")},
		archive:     archive,
		probeCommit: offeredCommit,
	}
	o.machine = lymrelease.Machine{
		Dirs:       tempDirs(t),
		Lym:        filepath.Join(bin, "lym"),
		Home:       home,
		Production: true,
		Probe: func(context.Context, string) (string, error) {
			o.probes++
			return o.probeCommit, o.probeErr
		},
		TempDir: func() (string, error) { return temp, nil },
	}
	writeFile(t, o.machine.Lym, "old lym", 0o755)
	writeFile(t, filepath.Join(home, lymrelease.InstalledPluginsPath), installedRecord, 0o644)
	writeFile(t, filepath.Join(lymrelease.PluginCacheDir(home, pluginRef), "old.md"), "old\n", 0o644)
	writeFile(t, o.parts.Lym, "lym build", 0o644)
	writeFile(t, o.parts.Plugin, string(archive), 0o644)
	o.manifest = lymrelease.Manifest{
		Commit:         offeredCommit,
		Serial:         offeredSerial,
		Platform:       lymrelease.ThisPlatform(),
		Plugin:         pluginRef,
		PluginTreeHash: lymrelease.TreeHash(hashed),
		LymSHA256:      lymBuildSHA256,
	}
	o.signed = o.sign(t, o.manifest)
	o.pin(t, o.signer.Public().(ed25519.PublicKey))
	return o
}

// sign returns manifest signed with the signer's key.
func (o *offer) sign(t *testing.T, manifest lymrelease.Manifest) lymrelease.Signed {
	t.Helper()
	signed, err := lymrelease.Sign(manifest, o.signer)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// pin makes key the one the receiving machine pins.
func (o *offer) pin(t *testing.T, key ed25519.PublicKey) {
	t.Helper()
	if err := lymrelease.WritePin(o.machine.Dirs, lymrelease.Pin{Machine: "signer", PublicKey: key}); err != nil {
		t.Fatal(err)
	}
}

// storeSerial puts a release of the given serial into the machine's release directory.
func (o *offer) storeSerial(t *testing.T, serial uint64) {
	t.Helper()
	manifest := o.manifest
	manifest.Serial = serial
	if err := os.MkdirAll(o.machine.Dirs.ReleaseDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := lymrelease.WriteRelease(o.machine.Dirs.ReleaseDir(), o.sign(t, manifest), bytes.NewReader(o.archive)); err != nil {
		t.Fatal(err)
	}
}

// refuse records the offered serial on the machine as refused for cause.
func (o *offer) refuse(t *testing.T, cause string) {
	t.Helper()
	if err := lymrelease.RecordRefused(o.machine.Dirs, lymrelease.Refusal{Serial: offeredSerial, Cause: cause}); err != nil {
		t.Fatal(err)
	}
}

// install installs the offered release on the machine and returns the error of doing so.
func (o *offer) install() error {
	return lymrelease.Install(context.Background(), o.machine, o.signed, o.parts)
}

// installedFiles stats the installed lym and a file of the plugin's cache, to tell a replaced file from a kept one.
func (o *offer) installedFiles(t *testing.T, more ...string) map[string]fs.FileInfo {
	t.Helper()
	files := map[string]fs.FileInfo{}
	for _, file := range append([]string{o.machine.Lym}, more...) {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		files[file] = info
	}
	return files
}

// assertKept fails when a file of before was replaced or removed.
func assertKept(t *testing.T, before map[string]fs.FileInfo) {
	t.Helper()
	for file, info := range before {
		after, err := os.Stat(file)
		if err != nil || !os.SameFile(info, after) {
			t.Errorf("%s was replaced or removed, stat error %v; want it kept", file, err)
		}
	}
}

// assertContent fails when file does not hold want.
func assertContent(t *testing.T, file, want string) {
	t.Helper()
	got, err := os.ReadFile(file)
	if err != nil || string(got) != want {
		t.Errorf("%s holds %q, %v; want %q", file, got, err, want)
	}
}

// assertHolds fails when the machine does not hold the offered release.
func assertHolds(t *testing.T, o *offer) {
	t.Helper()
	held, err := lymrelease.Holds(o.machine, o.manifest)
	if err != nil || !held {
		t.Errorf("Holds() = %v, %v; want true, nil", held, err)
	}
}

// assertNoRefusal fails when the machine records a refused release.
func assertNoRefusal(t *testing.T, o *offer) {
	t.Helper()
	if refusal, found, err := lymrelease.ReadRefused(o.machine.Dirs); found || err != nil {
		t.Errorf("ReadRefused() = %+v, %v, %v; want none", refusal, found, err)
	}
}

// assertNoStagedFile fails when anything but the installed lym is left beside it.
func assertNoStagedFile(t *testing.T, o *offer) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(o.machine.Lym))
	if err != nil || len(entries) != 1 {
		t.Errorf("the install directory holds %v, %v; want lym alone", entries, err)
	}
}

func TestDecide(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		change    func(t *testing.T, o *offer)
		want      lymrelease.Decision
		wantCause string
	}{
		{"NeitherKeyNorPin", func(t *testing.T, o *offer) {
			if err := lymrelease.ClearPin(o.machine.Dirs); err != nil {
				t.Fatal(err)
			}
		}, lymrelease.DecisionNone, "no release key"},
		{"AnotherKey", func(t *testing.T, o *offer) {
			o.pin(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize)).Public().(ed25519.PublicKey))
		}, lymrelease.DecisionNone, "does not verify"},
		{"AnotherPlatform", func(t *testing.T, o *offer) {
			o.manifest.Platform = "plan9/mips"
			o.signed = o.sign(t, o.manifest)
		}, lymrelease.DecisionNone, "plan9/mips"},
		{"OwnKey", func(t *testing.T, o *offer) {
			if err := lymrelease.ClearPin(o.machine.Dirs); err != nil {
				t.Fatal(err)
			}
			ensureKey(t, o.machine.Dirs)
			private, _, err := lymrelease.PrivateKey(o.machine.Dirs)
			if err != nil {
				t.Fatal(err)
			}
			o.signer = private
			o.signed = o.sign(t, o.manifest)
		}, lymrelease.DecisionNone, "signs releases"},
		{"OlderSerial", func(t *testing.T, o *offer) { o.storeSerial(t, offeredSerial+1) }, lymrelease.DecisionNone, "older"},
		{"RefusedSerial", func(t *testing.T, o *offer) { o.refuse(t, "probe failed") }, lymrelease.DecisionRefused, "probe failed"},
		{"DevBuild", func(_ *testing.T, o *offer) { o.machine.Production = false }, lymrelease.DecisionDev, "production deploy"},
		{"Current", func(t *testing.T, o *offer) {
			writeFile(t, o.machine.Lym, "lym build", 0o755)
			mirrorTar(t, o.archive, o.machine.Home)
		}, lymrelease.DecisionCurrent, ""},
		{"InPlaceWithItsInstallUnfinished", func(t *testing.T, o *offer) {
			writeFile(t, o.machine.Lym, "lym build", 0o755)
			mirrorTar(t, o.archive, o.machine.Home)
			writeFile(t, filepath.Join(o.machine.Dirs.ReleaseDir(), netdirs.ReleaseInstallMarkerName), "", 0o600)
		}, lymrelease.DecisionInstall, ""},
		{"Install", func(*testing.T, *offer) {}, lymrelease.DecisionInstall, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := newOffer(t)
			tt.change(t, o)

			got, err := lymrelease.Decide(o.machine, o.signed)

			if err != nil || got.Decision != tt.want || !strings.Contains(got.Cause, tt.wantCause) {
				t.Errorf("Decide() = %d, %q, %v; want %d with a cause holding %q", got.Decision, got.Cause, err, tt.want, tt.wantCause)
			}
			if tt.name != "RefusedSerial" {
				assertNoRefusal(t, o)
			}
		})
	}
}

func TestInstall(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("InstallsThenRenamesNothing", func(t *testing.T) {
		t.Parallel()
		o := newOffer(t)

		if err := o.install(); err != nil {
			t.Fatal(err)
		}
		assertHolds(t, o)
		assertContent(t, o.machine.Lym, "lym build")
		cache := lymrelease.PluginCacheDir(o.machine.Home, pluginRef)
		assertContent(t, filepath.Join(cache, "SKILL.md"), "skill\n")
		stored, found, err := lymrelease.ReadRelease(o.machine.Dirs.ReleaseDir())
		if err != nil || !found || !bytes.Equal(stored.Manifest, o.signed.Manifest) {
			t.Errorf("ReadRelease() = %q, %v, %v; want the offered manifest", stored.Manifest, found, err)
		}
		if serial, _, err := lymrelease.InstalledSerial(o.machine.Dirs.ReleaseDir()); serial != offeredSerial || err != nil {
			t.Errorf("InstalledSerial() = %d, %v; want %d", serial, err, offeredSerial)
		}
		assertNoStagedFile(t, o)

		before := o.installedFiles(t, filepath.Join(cache, "SKILL.md"))
		if err := o.install(); err != nil {
			t.Fatal(err)
		}
		assertKept(t, before)
		if o.probes != 1 {
			t.Errorf("probe calls = %d; want 1", o.probes)
		}
	})

	t.Run("CompletesAnInstallThatStoppedBeforeTheRelease", func(t *testing.T) {
		t.Parallel()
		o := newOffer(t)
		o.storeSerial(t, offeredSerial-1)
		mirrorTar(t, o.archive, o.machine.Home)
		kept := o.installedFiles(t, filepath.Join(lymrelease.PluginCacheDir(o.machine.Home, pluginRef), "SKILL.md"))
		delete(kept, o.machine.Lym)

		if err := o.install(); err != nil {
			t.Fatal(err)
		}

		assertKept(t, kept)
		assertHolds(t, o)
		if serial, _, err := lymrelease.ReleaseSerial(o.machine.Dirs.ReleaseDir()); serial != offeredSerial || err != nil {
			t.Errorf("ReleaseSerial() = %d, %v; want %d", serial, err, offeredSerial)
		}
	})

	refusals := []struct {
		name  string
		probe func(o *offer)
	}{
		{"ProbeFails", func(o *offer) { o.probeErr = errors.New("cannot parse") }},
		{"ProbeNamesAnotherCommit", func(o *offer) { o.probeCommit = "0ddba11" }},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := newOffer(t)
			tt.probe(o)
			before := o.installedFiles(t)

			err := o.install()

			var probeErr *lymrelease.ProbeError
			if !errors.As(err, &probeErr) {
				t.Fatalf("Install() = %v; want a *ProbeError", err)
			}
			assertKept(t, before)
			assertNoStagedFile(t, o)
			want := lymrelease.Refusal{Serial: offeredSerial, Cause: probeErr.Cause}
			if got, found, err := lymrelease.ReadRefused(o.machine.Dirs); got != want || !found || err != nil {
				t.Errorf("ReadRefused() = %+v, %v, %v; want %+v", got, found, err, want)
			}
		})
	}

	t.Run("InterruptedProbeRecordsNothing", func(t *testing.T) {
		t.Parallel()
		o := newOffer(t)
		o.probeErr = fmt.Errorf("%w: killed", lymrelease.ErrProbeInterrupted)
		before := o.installedFiles(t)

		err := o.install()

		var probeErr *lymrelease.ProbeError
		if !errors.Is(err, lymrelease.ErrProbeInterrupted) || errors.As(err, &probeErr) {
			t.Errorf("Install() = %v; want ErrProbeInterrupted", err)
		}
		assertKept(t, before)
		assertNoStagedFile(t, o)
		assertNoRefusal(t, o)
	})

	t.Run("OlderSerialRenamesNothing", func(t *testing.T) {
		t.Parallel()
		o := newOffer(t)
		o.storeSerial(t, offeredSerial+1)
		before := o.installedFiles(t)

		if err := o.install(); err != nil {
			t.Errorf("Install() = %v; want nil", err)
		}
		assertKept(t, before)
	})

	t.Run("RefusedSerialRenamesNothing", func(t *testing.T) {
		t.Parallel()
		o := newOffer(t)
		o.refuse(t, "probe failed")
		before := o.installedFiles(t)

		err := o.install()

		var probeErr *lymrelease.ProbeError
		if !errors.As(err, &probeErr) || probeErr.Cause != "probe failed" {
			t.Errorf("Install() = %v; want a *ProbeError with cause %q", err, "probe failed")
		}
		assertKept(t, before)
	})

	var escaping bytes.Buffer
	archive := tar.NewWriter(&escaping)
	if err := archive.WriteHeader(&tar.Header{Name: "../escaped-plugin-file", Typeflag: tar.TypeReg, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	mismatches := []struct {
		name    string
		part    func(parts lymrelease.Parts) string
		content string
	}{
		{"LymDiffers", func(parts lymrelease.Parts) string { return parts.Lym }, "another build"},
		// An empty tar unpacks to a tree with no file.
		{"PluginDiffers", func(parts lymrelease.Parts) string { return parts.Plugin }, string(make([]byte, 1024))},
		{"PluginEntryLeavesItsDirectory", func(parts lymrelease.Parts) string { return parts.Plugin }, escaping.String()},
	}
	for _, tt := range mismatches {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := newOffer(t)
			writeFile(t, tt.part(o.parts), tt.content, 0o644)
			before := o.installedFiles(t, filepath.Join(lymrelease.PluginCacheDir(o.machine.Home, pluginRef), "old.md"))

			err := o.install()

			var probeErr *lymrelease.ProbeError
			if err == nil || errors.As(err, &probeErr) {
				t.Errorf("Install() = %v; want an error that is no *ProbeError", err)
			}
			if o.probes != 0 {
				t.Errorf("probe calls = %d; want 0", o.probes)
			}
			assertKept(t, before)
			assertNoStagedFile(t, o)
			assertNoRefusal(t, o)
			// The extraction directory lies directly in the machine's temp directory, which is where the entry would land.
			tempDir, err := o.machine.TempDir()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(tempDir, "escaped-plugin-file")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("an entry was written outside the extraction directory: %v", err)
			}
		})
	}
}
