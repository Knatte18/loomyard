// cli_test.go covers the `lym peer` verbs through the command built over temporary directories.

package peercli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	releaseSeed = 1
	peerHub     = "git@example.com:org/hub.git"
	farmSSH     = "ssh://lymfarm@septim.lan:22"
	neveSSH     = "ssh://lymfarm@neve.lan:22"
	// foreignKeyLine is a line of the operator's authorized keys that no peer verb may touch.
	foreignKeyLine = "ssh-ed25519 AAAAforeign operator@laptop\n"
)

// harness is one machine's directories and seams.
type harness struct {
	dirs peerengine.Dirs
	d    deps
}

// newHarness returns the machine called name that trusts the release key of releaseSeed.
// Its policy directory exists, so a farm-user machine writes its policy file.
func newHarness(t *testing.T, name string, farmUser bool) *harness {
	t.Helper()
	state := t.TempDir()
	policyDir := filepath.Join(t.TempDir(), "policy")
	if err := os.Mkdir(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := peerengine.Dirs{
		Release:    lymrelease.Dirs{State: state, Credential: filepath.Join(state, lymdirs.CredentialDirName)},
		State:      state,
		PolicyFile: filepath.Join(policyDir, lymdirs.FarmPolicyFileName),
		Lym:        "/opt/operator/lym",
	}
	if err := os.MkdirAll(dirs.Release.Credential, 0o700); err != nil {
		t.Fatal(err)
	}
	dirs.AuthorizedKeys = filepath.Join(t.TempDir(), ".ssh", "authorized_keys")
	dirs.Path = "/usr/bin:/bin"
	if err := os.MkdirAll(filepath.Dir(dirs.AuthorizedKeys), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dirs.AuthorizedKeys, []byte(foreignKeyLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lymrelease.StoreKey(dirs.Release, releasekit.Signer(releaseSeed)); err != nil {
		t.Fatal(err)
	}
	return &harness{dirs: dirs, d: deps{
		dirs:       func() (peerengine.Dirs, error) { return dirs, nil },
		machine:    func() (string, error) { return name, nil },
		farmUser:   func() bool { return farmUser },
		inTent:     func() bool { return false },
		strandName: func() string { return "" },
		hubFarm:    func(string) (hubFarm, bool, error) { return hubFarm{}, false, nil },
		liveHubs:   func() ([]linkedHub, error) { return nil, nil },
		sshSession: func() (string, string) { return "", "" },
	}}
}

// run runs `lym peer <args>` and returns the exit code and output.
func (h *harness) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(newCommand(h.d), t.TempDir(), &out, args)
	return code, out.String()
}

// offerToken returns the token the machine hands peer, taken from the envelope's offer field.
func (h *harness) offerToken(t *testing.T, peer string, extra ...string) string {
	t.Helper()
	code, out := h.run(t, append([]string{"offer", peer}, extra...)...)
	if code != 0 {
		t.Fatalf("offer exit = %d, output %q; want 0", code, out)
	}
	_, after, found := strings.Cut(out, `"offer":"`)
	if !found {
		t.Fatalf("offer output %q; want an offer field", out)
	}
	token, _, _ := strings.Cut(after, `"`)
	return token
}

// record returns the peer record of the machine.
func (h *harness) record(t *testing.T) peerengine.Record {
	t.Helper()
	record, err := peerengine.ReadRecord(h.dirs)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestPeerVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a granting verb under a strand or in a tent is refused and leaves the record unchanged", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			args   []string
			tent   bool
			strand string
		}{
			{"approve under a strand", []string{"approve", "septim", "--hubs", peerHub}, false, "weaver-1"},
			{"approve in a tent", []string{"approve", "septim", "--hubs", peerHub}, true, ""},
			{"serve on under a strand", []string{"serve", "on"}, false, "weaver-1"},
			{"serve on in a tent", []string{"serve", "on"}, true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "neve", false)
				h.d.inTent = func() bool { return tt.tent }
				h.d.strandName = func() string { return tt.strand }
				code, out := h.run(t, tt.args...)
				if code == 0 || !strings.Contains(out, "outside any lym session") {
					t.Errorf("%v exit = %d, output %q; want a refusal naming a shell outside any lym session", tt.args, code, out)
				}
				if diff := cmp.Diff(peerengine.Record{}, h.record(t)); diff != "" {
					t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("an offer then an approval makes the peer listed, and a revoke on a farm-user machine drops it with its key note", func(t *testing.T) {
		t.Parallel()
		septim := newHarness(t, "septim", true)
		token := septim.offerToken(t, "neve", "--ssh", farmSSH)
		neve := newHarness(t, "neve", true)
		neve.offerToken(t, "septim", "--ssh", neveSSH)
		script := neve.dirs.SetupScriptPath()

		code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub)
		if code != 0 || !strings.Contains(out, script) {
			t.Fatalf("approve exit = %d, output %q; want 0 with a note naming the script %s", code, out, script)
		}
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "septim") || !strings.Contains(out, "approved here") {
			t.Errorf("list exit = %d, output %q; want it to name septim as approved here", code, out)
		}

		code, out = neve.run(t, "revoke", "septim")
		if code != 0 || !strings.Contains(out, "authorized_keys") || !strings.Contains(out, script) {
			t.Errorf("revoke exit = %d, output %q; want it to say the key stays in authorized_keys and name the script %s", code, out, script)
		}
		code, out = neve.run(t, "list")
		if code != 0 || strings.Contains(out, "approved here") {
			t.Errorf("list after revoke exit = %d, output %q; want the peer no longer approved", code, out)
		}

		if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
			t.Fatalf("approve after a revoke exit = %d, output %q; want 0", code, out)
		}
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "approved here") || strings.Contains(out, "revoked") {
			t.Errorf("list after a second approval exit = %d, output %q; want septim as approved alone", code, out)
		}
	})

	t.Run("list in a hub whose farm destination several peers match names gate.farm.peers", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		for _, name := range []string{"septim", "twin"} {
			token := newHarness(t, name, true).offerToken(t, "neve", "--ssh", farmSSH)
			if code, out := neve.run(t, "approve", name, "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve %s exit = %d, output %q; want 0", name, code, out)
			}
		}
		neve.d.hubFarm = func(string) (hubFarm, bool, error) { return hubFarm{SSH: farmSSH}, true, nil }

		code, out := neve.run(t, "list")

		if code != 0 || !strings.Contains(out, "matches several approved peers") {
			t.Errorf("list exit = %d, output %q; want it to say several peers match", code, out)
		}
	})

	t.Run("approve and revoke keep an own-user peer's relay key line in the authorized keys and leave a foreign line", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		ownUserOffer := func() string {
			septim := newHarness(t, "septim", false)
			if code, out := septim.run(t, "serve", "on", "--own-user"); code != 0 {
				t.Fatalf("serve on --own-user exit = %d, output %q; want 0", code, out)
			}
			return septim.offerToken(t, "neve")
		}
		farmUserOffer := func() string { return newHarness(t, "septim", true).offerToken(t, "neve", "--ssh", farmSSH) }
		approve := func(token string) {
			t.Helper()
			if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve exit = %d, output %q; want 0", code, out)
			}
		}
		// wantKeys is the authorized keys file while septim is approved with an own-user offer.
		wantKeys := func() string {
			key := strings.Fields(neve.record(t).Peers[0].PublicKey)
			return foreignKeyLine + `restrict,command="PATH='/usr/bin:/bin' '/opt/operator/lym' peer link septim" ` +
				key[0] + " " + key[1] + " lym-peer-septim\n"
		}
		checkKeys := func(step, want string) {
			t.Helper()
			got, err := os.ReadFile(neve.dirs.AuthorizedKeys)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("authorized keys after %s = %q; want %q", step, got, want)
			}
		}

		approve(ownUserOffer())
		checkKeys("an own-user approval", wantKeys())

		code, out := neve.run(t, "serve", "on", "--own-user")
		var envelope struct {
			Peer struct {
				Note string `json:"note"`
			} `json:"peer"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatalf("serve on --own-user output %q is not JSON: %v", out, err)
		}
		note := envelope.Peer.Note
		if code != 0 || !strings.Contains(note, "`lym peer offer septim`") || !strings.Contains(note, "`lym peer approve neve --offer <token>`") {
			t.Errorf("serve on --own-user exit = %d, note %q; want a note naming the fresh offer of septim", code, note)
		}

		approve(farmUserOffer())
		checkKeys("an approval of a farm-user offer", foreignKeyLine)

		approve(ownUserOffer())
		checkKeys("an own-user approval again", wantKeys())

		if code, out := neve.run(t, "revoke", "septim"); code != 0 {
			t.Fatalf("revoke exit = %d, output %q; want 0", code, out)
		}
		checkKeys("a revoke", foreignKeyLine)
	})

	t.Run("an offer of a destination with a port and no scheme is refused naming the ssh form", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", false)
		code, out := h.run(t, "offer", "neve", "--ssh", "lymfarm@septim.lan:2222")
		if code == 0 || !strings.Contains(out, "ssh://lymfarm@septim.lan:2222") {
			t.Errorf("offer exit = %d, output %q; want a refusal naming the ssh:// form", code, out)
		}
	})

	t.Run("serve off writes serving_off to the policy file", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", true)
		if code, out := neve.run(t, "serve", "off"); code != 0 {
			t.Fatalf("serve off exit = %d, output %q; want 0", code, out)
		}
		policy, err := peerengine.ReadPolicy(neve.dirs.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}
		if !policy.ServingOff {
			t.Errorf("ReadPolicy().ServingOff = false; want true after serve off")
		}
	})

	t.Run("list in a hub names an unapproved peer and an unmatched farm destination with the way forward", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.d.hubFarm = func(string) (hubFarm, bool, error) {
			return hubFarm{Peers: []string{"osl46"}, SSH: "ssh://lymfarm@farm.lan:2222"}, true, nil
		}
		code, out := neve.run(t, "list")
		want := []string{"osl46", "ssh://lymfarm@farm.lan:2222", "lym machine release trust", "lym peer approve", "peer setup script"}
		for _, text := range want {
			if code != 0 || !strings.Contains(out, text) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, text)
			}
		}
	})

	t.Run("an offer on a farm-user machine with another user's destination is refused naming the farm user", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", true)
		code, out := h.run(t, "offer", "neve", "--ssh", "ssh://root@septim.lan:22")
		if code == 0 || !strings.Contains(out, "ssh://"+lymdirs.FarmUserName+"@septim.lan:22") {
			t.Errorf("offer exit = %d, output %q; want a refusal naming the farm user's destination", code, out)
		}
	})
}

func TestPeerLinkRefusesAllButAnApprovedPeersHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := func(shortname string, enabled bool, peers ...string) linkedHub {
		return linkedHub{
			Shortname: shortname, Enabled: enabled, Peers: peers,
			Prime: &lymcwd.Location{HubPath: "/hubs/" + shortname, WorktreeName: "main"},
		}
	}
	hubs := []linkedHub{hub("alpha", true, "septim"), hub("beta", false, "septim"), hub("gamma", true, "twin")}
	tests := []struct {
		name       string
		peer       string
		command    string
		connection string
		tent       bool
		// want is the whole output when it starts with a brace, and otherwise the text the refusal holds.
		want string
	}{
		{"InsideATent", "septim", "hubs", "c", true, "sshd runs this verb"},
		{"WithNoCommand", "septim", "", "c", false, "are not both set"},
		{"WithNoConnection", "septim", "hubs", "", false, "are not both set"},
		{"AnUnapprovedPeer", "stranger", "hubs", "c", false, "lym peer approve"},
		{"AnotherCommand", "septim", "shell", "c", false, "`hubs` or `hub \\u003cshortname\\u003e`"},
		{"AHubThatIsOff", "septim", "hub beta", "c", false, "lym config gate --set farm.enabled=true"},
		{"AHubThatDoesNotNameThePeer", "septim", "hub gamma", "c", false, "--set 'farm.peers=[twin, septim]'"},
		{"AHubNoLiveEntryNames", "septim", "hub delta", "c", false, "no live hub of this machine has the short name delta"},
		{"HubsListsTheHubThatIsOnAndNamesThePeer", "septim", "hubs", "c", false, `{"ok":true,"peer":{"hubs":["alpha"]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			septim := newHarness(t, "septim", false)
			neve := newHarness(t, "neve", false)
			token := septim.offerToken(t, "neve")
			if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve exit = %d, output %q; want 0", code, out)
			}
			neve.d.inTent = func() bool { return tt.tent }
			neve.d.sshSession = func() (string, string) { return tt.command, tt.connection }
			neve.d.liveHubs = func() ([]linkedHub, error) { return hubs, nil }
			var out bytes.Buffer

			code := runLink(t.Context(), strings.NewReader(""), &out, neve.d, tt.peer)

			if strings.HasPrefix(tt.want, "{") {
				if code != 0 || strings.TrimSpace(out.String()) != tt.want {
					t.Errorf("runLink() = %d, %q; want 0, %q", code, out.String(), tt.want)
				}
				return
			}
			if code == 0 || !strings.Contains(out.String(), tt.want) {
				t.Errorf("runLink() = %d, %q; want a refusal holding %q", code, out.String(), tt.want)
			}
		})
	}
}

func TestUnlinkedHubPeersCountsAnOwnUserPeerOnlyWhenTheListNamesIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	record := peerengine.Record{Peers: []peerengine.Peer{{Name: "osl46", SSH: farmSSH, Mode: peerengine.ModeOwnUser}}}
	tests := []struct {
		name string
		hub  hubFarm
		// want is what the one line names; empty means no line.
		want string
	}{
		{"AMatchOfTheSSHAlone", hubFarm{SSH: farmSSH}, "matches osl46, which serves as its own user and is linked to a hub by gate.farm.peers alone"},
		{"AMatchTheListNames", hubFarm{SSH: farmSSH, Peers: []string{"osl46"}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines := unlinkedHubPeers(record, tt.hub, "neve")
			if tt.want == "" && len(lines) != 0 || tt.want != "" && (len(lines) != 1 || !strings.Contains(lines[0], tt.want)) {
				t.Errorf("unlinkedHubPeers() = %q; want %q", lines, tt.want)
			}
		})
	}
}
