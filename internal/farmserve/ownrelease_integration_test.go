// ownrelease_integration_test.go installs a pushed release of the built lym on the machine of an own-user farm.

package farmserve

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOwnUserFarmInstallsAReleaseAsItsMachineDoes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	build, err := lymrelease.FileSHA256(bin)
	mustDo(t, err)
	signer := releasekit.Signer(1)
	tests := []struct {
		name, commit string
		// held says the machine holds the release's lym before the release arrives, and records no release.
		held bool
		// wantRefusal is part of the refusal, empty for an installed release.
		wantRefusal string
	}{
		{"AReleaseWhoseLymPassesItsProbe", releasekit.ProbedCommit(t, bin), false, ""},
		{"AReleaseWhoseLymTheMachineHoldsAlready", releasekit.ProbedCommit(t, bin), true, ""},
		{"AReleaseWhoseLymNamesAnotherCommit", "another", false, `the release names "another"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installed := filepath.Join(t.TempDir(), "lym")
			if tt.held {
				lymbin.CopyExecutable(t, bin, installed)
			} else {
				mustDo(t, os.WriteFile(installed, []byte("earlier lym"), 0o755))
			}
			receiver := releasekit.Machine(t, installed)
			releasekit.Pin(t, receiver, signer)
			ref, pluginTar := releasekit.Plugin(t, "plugin")
			signed := releasekit.Release(t, signer, 30, tt.commit, bin, ref, pluginTar)
			manifest, err := lymrelease.Verify(signed, signer.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())
			mustDo(t, err)
			u := updaterIn(t, t.TempDir())
			u.opts.OwnUser = &OwnUser{Release: receiver}
			u.releases.buildID, u.releases.machine = build, &receiver
			arrived := filepath.Join(u.opts.InstallDir, "arrived")
			lymbin.CopyExecutable(t, bin, arrived)
			tar, err := os.Create(filepath.Join(u.opts.InstallDir, "plugin.tar"))
			mustDo(t, err)
			_, err = tar.Write(pluginTar)
			mustDo(t, err)
			release := &incomingRelease{signed: signed, manifest: manifest, tarPath: tar.Name(), tar: tar, whole: true}

			restart, refusal, _ := u.installOwn(&incomingUpdate{build: build, path: arrived, release: release})

			var hello farmwire.Hello
			u.releases.hello(&hello, 0)
			if tt.wantRefusal == "" {
				if restart != installed || hello.ReleaseRunning != 30 {
					t.Errorf("installOwn() = %q, refusal %q, then release %d runs; want a restart as %s running release 30",
						restart, refusal, hello.ReleaseRunning, installed)
				}
				return
			}
			if restart != "" || !strings.Contains(refusal, tt.wantRefusal) {
				t.Errorf("installOwn() = %q, refusal %q; want no restart and a refusal naming %q", restart, refusal, tt.wantRefusal)
			}
			if content, err := os.ReadFile(installed); err != nil || string(content) != "earlier lym" {
				t.Errorf("the installed lym after a refusal holds %d bytes, %v; want the earlier one kept", len(content), err)
			}
			if len(hello.ReleaseRefused) != 1 || hello.ReleaseRefused[0] != 30 {
				t.Errorf("Hello refused releases = %v; want release 30, so its caller pushes it no more", hello.ReleaseRefused)
			}
		})
	}
}
