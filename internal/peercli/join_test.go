// join_test.go covers `lym peer join`: the role it records and what it refuses.
// It also covers what the join removes of an earlier build's record.

package peercli

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// foundKey is the public key a found machine answers with.
const foundKey = "ssh-ed25519 AAAAfound"

// releaseKey returns the release public key of seed in standard base64.
func releaseKey(seed byte) string {
	return lymrelease.EncodeKey(netkit.Signer(seed).Public().(ed25519.PublicKey))
}

// finds has h's join find the machines of found.
func (h *harness) finds(found ...peerservice.Found) {
	h.d.askRound = func(context.Context, peerengine.Dirs, string) ([]peerservice.Found, error) { return found, nil }
}

// foundAt returns the machine called name that announces itself at address with a host key told apart by key.
func foundAt(name, address string, key byte) peerservice.LocalMachine {
	return peerservice.LocalMachine{
		Machine: name, Address: netip.MustParseAddrPort(address), HostKey: "SHA256:" + strings.Repeat(string(key), 43),
	}
}

// hears has h's machine hear machines on the local network, where it cannot announce itself.
// Each of them shows the host key it announces.
func (h *harness) hears(machines ...peerservice.LocalMachine) {
	h.d.localFinding = func(peerengine.Dirs) (peerservice.LocalFinding, error) {
		return peerservice.LocalFinding{Machines: machines, CannotAnnounce: "no host key"}, nil
	}
	h.d.hostKeyOf = func(context.Context, peerservice.LocalMachine) (string, error) { return "ssh-ed25519 AAAAhost", nil }
}

// answers has machines answer h's machine when it asks the local network, where it has heard none.
// Each of them shows the host key it names.
func (h *harness) answers(machines ...peerservice.LocalMachine) {
	h.hears()
	h.d.askLocal = func(context.Context, string, string) ([]peerservice.LocalMachine, error) { return machines, nil }
}

// trustNoRelease removes h's release key, so that its machine trusts none.
func (h *harness) trustNoRelease(t *testing.T) {
	t.Helper()
	if err := os.Remove(filepath.Join(h.dirs.Release.Credential, netdirs.ReleaseKeyFileName)); err != nil {
		t.Fatal(err)
	}
}

// pinned returns the machine and the key h's machine has pinned, both empty with no pin.
func (h *harness) pinned(t *testing.T) (string, string) {
	t.Helper()
	pin, found, err := lymrelease.ReadPin(h.dirs.Release)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		return "", ""
	}
	return pin.Machine, lymrelease.EncodeKey(pin.PublicKey)
}

// joinEnvelope is the part of a join's output the tests read.
type joinEnvelope struct {
	Error string `json:"error"`
	Peer  struct {
		Role      string   `json:"role"`
		Dropped   []string `json:"dropped"`
		Restart   string   `json:"restart"`
		Next      string   `json:"next"`
		RootSteps []string `json:"root_steps"`
	} `json:"peer"`
}

// join runs `lym peer join` with args and returns the exit code and the decoded output.
func (h *harness) join(t *testing.T, args ...string) (int, joinEnvelope) {
	t.Helper()
	code, out := h.run(t, append([]string{"join"}, args...)...)
	var envelope joinEnvelope
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("join output %q is not JSON: %v", out, err)
	}
	return code, envelope
}

const (
	// farHostKey is the host key the operator confirms in a session with a far machine, and farFingerprint its fingerprint.
	farHostKey     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	farFingerprint = "SHA256:kmYcvdi2GkPeWxB6XLjrZB8JHsy2Hm8luHMFp9GMvqk"
)

// pipeAdmission is a session with a far machine whose `admit` runs in this process over pipes.
type pipeAdmission struct {
	lineAdmission
	sessionHostKeys
	toFar   io.Closer
	fromFar io.Closer
	done    <-chan struct{}
}

// Close closes the session's pipes and returns once the far `admit` has ended.
func (a *pipeAdmission) Close() error {
	err := errors.Join(a.toFar.Close(), a.fromFar.Close())
	<-a.done
	return err
}

// logsInTo has h's join over SSH reach far, in place of any destination.
func (h *harness) logsInTo(far *harness) {
	far.d.sshSession = func() (string, string) { return "", "192.0.2.1 50000 192.0.2.2 22" }
	h.d.openAdmission = func(ctx context.Context, _ peerengine.Dirs, _ sshLogin, machine string) (sshAdmission, error) {
		hostKeys := filepath.Join(h.dirs.State, "session-host-keys")
		if err := os.WriteFile(hostKeys, []byte("far.lan "+farHostKey+"\n"), 0o600); err != nil {
			return nil, err
		}
		farIn, toFar := io.Pipe()
		fromFar, farOut := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			runAdmit(ctx, farIn, farOut, far.d, machine)
			_, _ = farIn.Close(), farOut.Close()
		}()
		return &pipeAdmission{
			lineAdmission: lineAdmission{out: toFar, in: bufio.NewReader(fromFar)}, toFar: toFar, fromFar: fromFar, done: done,
			sessionHostKeys: sessionHostKeys(hostKeys),
		}, nil
	}
}

// rename gives h's machine the name name.
func (h *harness) rename(name string) {
	h.name = name
	h.d.machine = func() (string, error) { return name, nil }
}

// wantOwnKeys fails the test unless each of a and b holds the other alone, under the key the other signs with toward it.
func wantOwnKeys(t *testing.T, step string, a, b *harness) {
	t.Helper()
	of, at := a.record(t).Peers, b.record(t).Peers
	if len(of) != 1 || len(at) != 1 || of[0].Name != b.name || at[0].Name != a.name {
		t.Fatalf("%s: peers of %s = %+v and of %s = %+v; want each other alone", step, a.name, of, b.name, at)
	}
	for _, side := range []struct {
		holds peerengine.Peer
		signs *harness
		at    string
	}{{of[0], b, a.name}, {at[0], a, b.name}} {
		key, err := peerengine.DiscoveryKey(side.signs.dirs, side.at, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if side.holds.PublicKey != key {
			t.Errorf("%s: the key recorded for %s = %q; want the one it signs with, %q", step, side.signs.name, side.holds.PublicKey, key)
		}
	}
}

// linkSeptim links h with a new own-user machine septim, which names one hub.
func (h *harness) linkSeptim(t *testing.T) {
	t.Helper()
	h.link(t, newHarness(t, "septim", false), peerengine.ModeOwnUser, "", peerengine.OfferHub{Origin: peerHub})
}

func TestPeerJoin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		farmUser bool
		run      func(t *testing.T, neve *harness)
	}{
		{"a first join with no flag records a joined machine with no role and starts the peer service", true, func(t *testing.T, neve *harness) {
			code, got := neve.join(t)

			if code != 0 || !strings.Contains(got.Peer.Role, "no role") || !strings.Contains(got.Peer.Restart, "restarted") {
				t.Fatalf("join = exit %d, %+v; want 0, no role and a restarted peer service", code, got)
			}
			// Two per 16 of the harness's 4 threads is 1 slot.
			want := peerengine.Record{Joined: true, Slots: 1, Mode: peerengine.ModeFarmUser, SSHPort: "22"}
			if diff := cmp.Diff(want, neve.record(t)); diff != "" {
				t.Errorf("record mismatch (-want +got):\n%s", diff)
			}
			if starts := neve.callsHolding("--user start", netdirs.PeerServiceUnitName); len(starts) != 1 || len(neve.asked) != 1 {
				t.Errorf("peer service starts = %q, questions %q; want one of each", starts, neve.asked)
			}
		}},
		{"a first join with no --slots takes the live hubs' retired farm slots, or their largest gate slots", true, func(t *testing.T, neve *harness) {
			for _, tt := range []struct {
				hubs []linkedHub
				want int
			}{
				{[]linkedHub{{Slots: 6}, {Slots: 3, RetiredFarmSlots: 8}}, 8},
				{[]linkedHub{{Slots: 6}, {Slots: 3}}, 6},
			} {
				h := newUnjoinedHarness(t, "neve", true)
				h.d.liveHubs = func() ([]linkedHub, error) { return tt.hubs, nil }

				if code, got := h.join(t); code != 0 || h.record(t).Slots != tt.want {
					t.Errorf("join with hubs %+v = exit %d, error %q, pool %d; want 0 and %d", tt.hubs, code, got.Error, h.record(t).Slots, tt.want)
				}
			}
		}},
		{"no terminal and a strand are refused and leave the record as it was", true, func(t *testing.T, neve *harness) {
			refusals := map[string]func(){
				"NoTerminal":   func() { neve.d.terminal = func() bool { return false } },
				"UnderAStrand": func() { neve.d.strandName = func() string { return "weaver-1" } },
			}
			for name, arrange := range refusals {
				neve.d.terminal, neve.d.strandName = func() bool { return true }, func() string { return "" }
				arrange()
				code, got := neve.join(t, "--send")
				if code == 0 || !strings.Contains(got.Error, "outside any lym session") {
					t.Errorf("%s: join = exit %d, error %q; want a refusal naming a shell outside any lym session", name, code, got.Error)
				}
			}
			if diff := cmp.Diff(peerengine.Record{}, neve.record(t)); diff != "" || len(neve.asked) != 0 {
				t.Errorf("record after the refusals (-want +got):\n%s\nquestions %q; want none", diff, neve.asked)
			}
		}},
		{"a later join changes only what its flags name, and a none or false value drops a part", true, func(t *testing.T, neve *harness) {
			if code, got := neve.join(t, "--send", "--slots", "3"); code != 0 {
				t.Fatalf("first join = exit %d, error %q; want 0", code, got.Error)
			}
			neve.linkSeptim(t)
			// role is the part of the record a join's flags set.
			type role struct {
				Send, Relay, FarmAll, Farmed, TrustOrch bool
				Slots                                   int
			}
			steps := []struct {
				args []string
				want role
				// shown is what the question of the step holds.
				shown string
			}{
				{[]string{"--farm-for", "septim", "--trust-orch", "septim"}, role{Send: true, Farmed: true, TrustOrch: true, Slots: 3}, "for septim"},
				{[]string{"--relay"}, role{Send: true, Relay: true, Farmed: true, TrustOrch: true, Slots: 3}, "relay: "},
				{[]string{"--relay=false"}, role{Send: true, Farmed: true, TrustOrch: true, Slots: 3}, "stops relaying"},
				{[]string{"--send=false"}, role{Farmed: true, TrustOrch: true, Slots: 3}, "for septim"},
				{[]string{"--farm-for", "none"}, role{TrustOrch: true, Slots: 3}, "stops running tier runs for: septim"},
				{[]string{"--farm-for", "all", "--trust-orch", "none"}, role{FarmAll: true, Slots: 3}, "stops trusting the orch of: septim"},
			}
			for _, step := range steps {
				code, got := neve.join(t, step.args...)
				record := neve.record(t)
				peer := record.Peers[0]
				held := role{Send: record.Send, Relay: record.Relay, FarmAll: record.FarmAll, Farmed: peer.Farmed, TrustOrch: peer.TrustOrch, Slots: record.Slots}
				if code != 0 || held != step.want {
					t.Fatalf("join %v = exit %d, error %q, role %+v; want 0 and %+v", step.args, code, got.Error, held, step.want)
				}
				if asked := neve.asked[len(neve.asked)-1]; !strings.Contains(asked, step.shown) {
					t.Errorf("join %v asked %q; want it to hold %q", step.args, asked, step.shown)
				}
			}
		}},
		{"a name that is neither linked nor found is refused before the yes, naming both lists", true, func(t *testing.T, neve *harness) {
			if code, got := neve.join(t); code != 0 {
				t.Fatalf("join = exit %d, error %q; want 0", code, got.Error)
			}
			neve.linkSeptim(t)
			neve.finds(peerservice.Found{Machine: "osl", PublicKey: foundKey})
			before, asked := neve.record(t), len(neve.asked)

			code, got := neve.join(t, "--trust-orch", "stranger")

			if code == 0 || !strings.Contains(got.Error, "linked: septim") || !strings.Contains(got.Error, "found: osl") {
				t.Errorf("join --trust-orch stranger = exit %d, error %q; want a refusal naming both lists", code, got.Error)
			}
			if diff := cmp.Diff(before, neve.record(t)); diff != "" || len(neve.asked) != asked {
				t.Errorf("record after the refusal (-want +got):\n%s\nquestions %q", diff, neve.asked[asked:])
			}
		}},
		{"a join pins the one shown release key and adds an unproven entry for a named found machine", true, func(t *testing.T, neve *harness) {
			neve.trustNoRelease(t)
			neve.finds(
				peerservice.Found{Machine: "septim", PublicKey: foundKey, ReleaseKey: releaseKey(2), Node: "node-septim"},
				peerservice.Found{Machine: "osl", PublicKey: "ssh-ed25519 AAAAosl", ReleaseKey: releaseKey(2)},
			)
			neve.d.slackMachines = func() ([]string, error) { return []string{"osl", "elsewhere"}, nil }

			code, got := neve.join(t, "--farm-for", "septim")

			if code != 0 {
				t.Fatalf("join = exit %d, error %q; want 0", code, got.Error)
			}
			for _, shown := range []string{releaseKey(2) + ", named by: septim, osl", "not trusted over a link: osl;"} {
				if !strings.Contains(neve.asked[0], shown) {
					t.Errorf("join asked %q; want it to hold %q", neve.asked[0], shown)
				}
			}
			if machine, key := neve.pinned(t); machine != "septim" || key != releaseKey(2) {
				t.Errorf("pin = %s, %s; want septim's key", machine, key)
			}
			want := []peerengine.Peer{{
				Name: "septim", PublicKey: foundKey, KeyFile: netdirs.PeerKeyPrefix + "septim",
				Hubs: []peerengine.AcceptedHub{}, Farmed: true, Node: "node-septim",
			}}
			if diff := cmp.Diff(want, neve.record(t).Peers); diff != "" {
				t.Errorf("peers mismatch (-want +got):\n%s", diff)
			}
		}},
		{"two different release keys pin none", true, func(t *testing.T, neve *harness) {
			neve.trustNoRelease(t)
			neve.finds(
				peerservice.Found{Machine: "septim", PublicKey: foundKey, ReleaseKey: releaseKey(2)},
				peerservice.Found{Machine: "osl", PublicKey: "ssh-ed25519 AAAAosl", ReleaseKey: releaseKey(3)},
			)

			code, got := neve.join(t)

			if code != 0 || !strings.Contains(neve.asked[0], "lym machine release trust") {
				t.Fatalf("join = exit %d, error %q, asked %q; want 0 and the pin verb named", code, got.Error, neve.asked)
			}
			if machine, key := neve.pinned(t); key != "" {
				t.Errorf("pin = %s, %s; want none", machine, key)
			}
		}},
		{"an answer of no pins no key and adds no entry", true, func(t *testing.T, neve *harness) {
			neve.trustNoRelease(t)
			neve.finds(peerservice.Found{Machine: "septim", PublicKey: foundKey, ReleaseKey: releaseKey(2)})
			neve.answer = false

			code, got := neve.join(t, "--farm-for", "septim")

			if _, key := neve.pinned(t); code == 0 || key != "" || len(neve.record(t).Peers) != 0 {
				t.Errorf("join = exit %d, error %q, pin %q, peers %+v; want a refusal, no pin and no entry",
					code, got.Error, key, neve.record(t).Peers)
			}
		}},
		{"a found machine under a new name on a blocked node is refused", true, func(t *testing.T, neve *harness) {
			neve.finds(peerservice.Found{Machine: "septim", PublicKey: foundKey, Node: "node-septim"})
			if code, got := neve.join(t, "--farm-for", "septim"); code != 0 {
				t.Fatalf("join = exit %d, error %q; want 0", code, got.Error)
			}
			if code, out := neve.run(t, "block", "septim"); code != 0 {
				t.Fatalf("block = exit %d, output %q; want 0", code, out)
			}
			neve.finds(peerservice.Found{Machine: "renamed", PublicKey: "ssh-ed25519 AAAAnew", Node: "node-septim"})

			code, got := neve.join(t, "--farm-for", "renamed")

			if code == 0 || !strings.Contains(got.Error, "lym peer block septim --remove") || len(neve.record(t).Peers) != 0 {
				t.Errorf("join = exit %d, error %q, peers %+v; want a refusal naming the block and no entry",
					code, got.Error, neve.record(t).Peers)
			}
		}},
		{"a found machine under a new name with a recorded key binds to that entry", true, func(t *testing.T, neve *harness) {
			if code, got := neve.join(t); code != 0 {
				t.Fatalf("join = exit %d, error %q; want 0", code, got.Error)
			}
			neve.linkSeptim(t)
			neve.finds(peerservice.Found{Machine: "renamed", PublicKey: neve.record(t).Peers[0].PublicKey})

			code, got := neve.join(t, "--farm-for", "renamed")

			peers := neve.record(t).Peers
			if code != 0 || len(peers) != 1 || peers[0].Name != "septim" || !peers[0].Farmed {
				t.Errorf("join = exit %d, error %q, peers %+v; want septim alone, farmed", code, got.Error, peers)
			}
		}},
		{"an answer of no changes nothing", true, func(t *testing.T, neve *harness) {
			neve.answer = false

			code, got := neve.join(t, "--send")

			if code == 0 || !strings.Contains(got.Error, "nothing changed") || len(neve.systemd.Calls) != 0 {
				t.Errorf("join = exit %d, error %q, calls %q; want a refusal and no call", code, got.Error, neve.systemd.Calls)
			}
			if diff := cmp.Diff(peerengine.Record{}, neve.record(t)); diff != "" {
				t.Errorf("record mismatch (-want +got):\n%s", diff)
			}
		}},
		{"a record of an earlier build loses its peers, their keys and key lines", true, func(t *testing.T, neve *harness) {
			neve.linkSeptim(t)
			// The earlier build wrote the key line of a peer on a machine that had not joined.
			earlier := foreignKeyLine + "ssh-ed25519 AAAAseptim lym-peer-septim\n"
			if err := os.WriteFile(neve.dirs.AuthorizedKeys, []byte(earlier), 0o600); err != nil {
				t.Fatal(err)
			}

			code, got := neve.join(t)

			if code != 0 || cmp.Diff([]string{"septim"}, got.Peer.Dropped) != "" || !strings.Contains(neve.asked[len(neve.asked)-1], "septim") {
				t.Fatalf("join = exit %d, %+v, asked %q; want 0 and septim shown and dropped", code, got, neve.asked)
			}
			record := neve.record(t)
			if len(record.Peers) != 0 {
				t.Errorf("record = %+v; want no peer", record)
			}
			if _, err := os.Stat(neve.dirs.KeyPath("septim")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Stat(septim's key) = %v; want it gone", err)
			}
			if after, err := os.ReadFile(neve.dirs.AuthorizedKeys); err != nil || string(after) != foreignKeyLine {
				t.Errorf("authorized keys = %q, %v; want the foreign line alone", after, err)
			}
		}},
		{"a join over SSH records both machines, and its lists may name the far one", false, func(t *testing.T, neve *harness) {
			septim := newHarness(t, "septim", false)
			neve.logsInTo(septim)

			code, got := neve.join(t, "--ssh", "operator@septim.lan", "--trust-orch", "septim")

			if code != 0 || len(neve.asked) != 1 || !strings.Contains(neve.asked[0], "over SSH") {
				t.Fatalf("join = exit %d, error %q, questions %q; want 0 and one question naming the link", code, got.Error, neve.asked)
			}
			wantOwnKeys(t, "a join", neve, septim)
			near, far := neve.record(t).Peers[0], septim.record(t).Peers[0]
			if near.SSHLink != (peerengine.SSHLink{Destination: "operator@septim.lan", HostKey: farFingerprint}) || !near.Proven || !near.TrustOrch {
				t.Errorf("the joining side's entry = %+v; want a proven, trusted peer at the destination, found again by its host key", near)
			}
			if far.SSHLink != (peerengine.SSHLink{Admitted: true}) || !far.Proven || far.TrustOrch {
				t.Errorf("the far side's entry = %+v; want a proven, admitted peer it does not trust", far)
			}
			keys, err := os.ReadFile(septim.dirs.AuthorizedKeys)
			if err != nil || !strings.Contains(string(keys), "peer link neve") {
				t.Errorf("the far side's authorized keys = %q, %v; want the key line of neve", keys, err)
			}
			if kept, err := os.ReadFile(neve.dirs.HostKeyPath("septim")); err != nil || string(kept) != "* "+farHostKey+"\n" {
				t.Errorf("the confirmed host key = %q, %v; want it kept for any address", kept, err)
			}
		}},
		{"a join by name links a machine found on the local network once its host key is confirmed", false, func(t *testing.T, _ *harness) {
			found := foundAt("septim", "192.168.1.6:2222", 's')
			for step, arrange := range map[string]func(neve *harness){
				"a machine heard before": func(neve *harness) {
					neve.joinAs(t, peerengine.JoinRequest{})
					neve.hears(found)
				},
				"a first join, which nobody was heard before": func(neve *harness) { neve.answers(found) },
			} {
				neve, septim := newUnjoinedHarness(t, "neve", false), newHarness(t, "septim", false)
				neve.logsInTo(septim)
				arrange(neve)

				code, got := neve.join(t, "alice@septim")

				if code != 0 || len(neve.asked) != 2 || !strings.Contains(neve.asked[0], found.HostKey) {
					t.Fatalf("%s: join = exit %d, error %q, questions %q; want 0, and the host key shown before the join's question",
						step, code, got.Error, neve.asked)
				}
				wantOwnKeys(t, step, neve, septim)
				want := peerengine.SSHLink{Destination: "ssh://alice@192.168.1.6:2222", HostKey: found.HostKey}
				if record := neve.record(t); !record.Joined || record.Peers[0].SSHLink != want {
					t.Errorf("%s: the joining side's record = %+v; want it joined, with the link %+v", step, record, want)
				}
			}
		}},
		{"a join by a name that leads to no one proven machine is refused before any login", false, func(t *testing.T, neve *harness) {
			neve.d.openAdmission = func(context.Context, peerengine.Dirs, sshLogin, string) (sshAdmission, error) {
				t.Error("the join logged in")
				return nil, errors.New("no login")
			}
			one, two := foundAt("septim", "192.168.1.6:22", 's'), foundAt("septim", "192.168.1.7:22", 't')
			// refused fails the test unless a join with args is refused with an error that holds want.
			refused := func(step, want string, args ...string) {
				t.Helper()
				if code, got := neve.join(t, args...); code == 0 || !strings.Contains(got.Error, want) {
					t.Errorf("%s: join %v = exit %d, error %q; want a refusal naming %q", step, args, code, got.Error, want)
				}
			}
			neve.d.wsl = func() (string, bool) { return "Ubuntu-24.04", true }
			refused("a WSL distribution that has not joined", "Windows host", "septim")
			neve.d.wsl = func() (string, bool) { return "", false }
			neve.answers(one)
			refused("a name no machine answers to", "found: septim", "osl")
			refused("a name no machine answers to, with its likely cause", "UDP port 42100", "osl")
			refused("a name and --ssh", "only one of the two", "septim", "--ssh", "operator@septim.lan")
			neve.answers(one, two)
			refused("a name two machines answer to", "--ssh", "septim")
			neve.joinAs(t, peerengine.JoinRequest{})
			neve.hears(one, two)
			refused("a name two machines claim", "--ssh", "septim")
			// Nobody answers from here on, so a heard address that shows no key is the last one tried.
			neve.answers()
			neve.hears(one)
			neve.d.hostKeyOf = func(context.Context, peerservice.LocalMachine) (string, error) {
				return "", errors.New("another host key")
			}
			refused("a host key that is not the announced one", "another host key", "septim")
			neve.hears(one)
			neve.answer = false
			refused("an answer of no to the host key", "nothing changed", "septim")
			if peers := neve.record(t).Peers; len(peers) != 0 {
				t.Errorf("peers after the refusals = %+v; want none", peers)
			}
		}},
		{"a machine that answers under another name than it announces is refused", false, func(t *testing.T, neve *harness) {
			neve.joinAs(t, peerengine.JoinRequest{})
			other := newHarness(t, "other", false)
			neve.logsInTo(other)
			neve.hears(foundAt("septim", "192.168.1.6:22", 's'))

			code, got := neve.join(t, "septim")

			if code == 0 || !strings.Contains(got.Error, "says it is called other") || len(other.record(t).Peers) != 0 {
				t.Errorf("join = exit %d, error %q; want a refusal and no peer on the far side", code, got.Error)
			}
		}},
		{"an answer of no over SSH leaves both machines as they were", false, func(t *testing.T, neve *harness) {
			septim := newHarness(t, "septim", false)
			neve.logsInTo(septim)
			neve.answer = false
			before := septim.record(t)

			code, got := neve.join(t, "--ssh", "operator@septim.lan")

			if code == 0 || !strings.Contains(got.Error, "nothing changed") {
				t.Errorf("join = exit %d, error %q; want a refusal saying nothing changed", code, got.Error)
			}
			if diff := cmp.Diff(before, septim.record(t)); diff != "" || neve.record(t).Joined {
				t.Errorf("record of the far side (-want +got):\n%s\nthe joining side = %+v; want no join", diff, neve.record(t))
			}
		}},
		{"a far machine that has not joined is refused naming the join there", false, func(t *testing.T, neve *harness) {
			neve.logsInTo(newUnjoinedHarness(t, "septim", false))

			code, got := neve.join(t, "--ssh", "operator@septim.lan")

			if code == 0 || !strings.Contains(got.Error, "`lym peer join` on septim") || len(neve.asked) != 0 {
				t.Errorf("join = exit %d, error %q, questions %q; want a refusal before any question", code, got.Error, neve.asked)
			}
		}},
		{"a far machine that trusts no release key pins the shown one", false, func(t *testing.T, neve *harness) {
			septim := newHarness(t, "septim", false)
			septim.trustNoRelease(t)
			neve.logsInTo(septim)

			code, got := neve.join(t, "--ssh", "operator@septim.lan")

			if code != 0 || !strings.Contains(neve.asked[0], "septim trusts no release key") {
				t.Fatalf("join = exit %d, error %q, asked %q; want 0 and the pin there shown", code, got.Error, neve.asked)
			}
			if machine, key := septim.pinned(t); machine != "neve" || key != releaseKey(releaseSeed) {
				t.Errorf("pin on the far side = %s, %s; want neve's release key", machine, key)
			}
		}},
		{"a machine with a new key is taken and loses the flags of the join", false, func(t *testing.T, neve *harness) {
			neve.logsInTo(newHarness(t, "septim", false))
			// A farm server that already serves keeps the farm role's start from running the probe of the harness's lym.
			neve.systemd.SetState(netdirs.OwnFarmServerUnitName, "active")
			if code, got := neve.join(t, "--ssh", "operator@septim.lan", "--farm-for", "septim", "--trust-orch", "septim"); code != 0 {
				t.Fatalf("first join = exit %d, error %q; want 0", code, got.Error)
			}
			first := neve.record(t).Peers[0]
			reinstalled := newHarness(t, "septim", false)
			neve.logsInTo(reinstalled)

			code, got := neve.join(t, "--ssh", "operator@septim.lan")

			if code != 0 {
				t.Fatalf("second join = exit %d, error %q; want 0", code, got.Error)
			}
			wantOwnKeys(t, "a new key", neve, reinstalled)
			if peer := neve.record(t).Peers[0]; peer.PublicKey == first.PublicKey || peer.Farmed || peer.TrustOrch {
				t.Errorf("the entry = %+v; want the new key and neither flag", peer)
			}
		}},
		{"a join after either machine was renamed leaves each the key the other signs with", false, func(t *testing.T, neve *harness) {
			septim := newHarness(t, "septim", false)
			neve.logsInTo(septim)
			for _, step := range []struct {
				name    string
				renamed *harness
			}{{"", nil}, {"nova", neve}, {"sigma", septim}} {
				if step.renamed != nil {
					step.renamed.rename(step.name)
				}
				if code, got := neve.join(t, "--ssh", "operator@septim.lan"); code != 0 {
					t.Fatalf("join after the rename to %q = exit %d, error %q; want 0", step.name, code, got.Error)
				}
				wantOwnKeys(t, "a rename to "+step.name, neve, septim)
			}
		}},
		{"one join in WSL records the role at once, and the setup scripts bring it into effect", false, func(t *testing.T, _ *harness) {
			const distro = "Ubuntu-24.04"
			for _, tt := range []struct {
				args []string
				farm bool
				mode peerengine.Mode
			}{
				{[]string{"--send"}, false, ""},
				{[]string{"--farm-for", "all"}, true, peerengine.ModeFarmUser},
			} {
				neve := newUnjoinedHarness(t, "neve", false)
				neve.d.wsl = func() (string, bool) { return distro, true }
				// ranWindows writes the setup record a Windows script of revision leaves.
				ranWindows := func(revision int) {
					if err := os.MkdirAll(neve.dirs.SetupRecordDir, 0o755); err != nil {
						t.Fatal(err)
					}
					content := fmt.Sprintf(`{"revision":%d,"port":"2222","farm":%t}`, revision, tt.farm)
					path := filepath.Join(neve.dirs.SetupRecordDir, netdirs.WindowsSetupRecordName)
					if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				// windowNames fails the test unless the farm window names a missing step that holds want.
				windowNames := func(want string) {
					t.Helper()
					if step, err := peerengine.MissingFarmStep(neve.dirs, neve.d.farmUser(), distro); err != nil || !strings.Contains(step, want) {
						t.Errorf("join %v: the farm window's missing step = %q, %v; want it to name %q", tt.args, step, err, want)
					}
				}
				windowNames("`lym peer join --farm-for all`")

				// A name binds to the key its machine answers with, so it waits until this machine reads the tailnet.
				code, got := neve.join(t, "--trust-orch", "septim")
				if code != 0 || !strings.Contains(got.Peer.Next, "lym peer join") || neve.record(t).Joined || len(neve.asked) != 0 {
					t.Errorf("join of an unread name = exit %d, %+v, questions %q; want no join and to join again", code, got, neve.asked)
				}

				// The scripts below revision 4 feed no tailnet status.
				ranWindows(3)
				code, got = neve.join(t, tt.args...)

				joined := neve.record(t)
				if code != 0 || len(neve.asked) != 1 || !joined.Joined || joined.Send == tt.farm || joined.FarmAll != tt.farm {
					t.Fatalf("join %v = exit %d, error %q, questions %q, record %+v; want the role on one yes",
						tt.args, code, got.Error, neve.asked, joined)
				}
				if len(got.Peer.RootSteps) != 1 || !strings.HasPrefix(got.Peer.RootSteps[0], "Windows script") ||
					strings.Contains(got.Peer.Next, "lym peer join") || len(neve.systemd.Calls) != 0 {
					t.Errorf("join %v = %+v, calls %q; want the Windows script alone, no second join and no start",
						tt.args, got.Peer, neve.systemd.Calls)
				}
				script, err := os.ReadFile(neve.dirs.WindowsSetupScriptPath())
				if err != nil || strings.Contains(string(script), "useradd") != tt.farm {
					t.Errorf("join %v: the Windows script = %q, %v; want a farm's script = %v", tt.args, script, err, tt.farm)
				}
				if tt.farm {
					windowNames("Windows script")
				}

				// The Windows script makes the farm user, and ends with the start step.
				ranWindows(peerengine.WindowsSetupRevision)
				neve.d.farmUser = func() bool { return tt.farm }
				if code, got := neve.start(t); code != 0 || neve.record(t).Mode != tt.mode {
					t.Errorf("join %v: start once the script ran = exit %d, error %q, mode %q; want 0 and mode %q",
						tt.args, code, got.Error, neve.record(t).Mode, tt.mode)
				}
				if starts := neve.callsHolding("--user start", netdirs.PeerServiceUnitName); len(starts) != 1 {
					t.Errorf("join %v: peer service starts = %q; want one", tt.args, starts)
				}
				if tt.farm {
					windowNames("peer setup script")
				}
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newUnjoinedHarness(t, "neve", tt.farmUser))
		})
	}
}
