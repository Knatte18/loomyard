// setup_integration_test.go reads the peer setup script that a farm-user machine's record verbs write.
// It has the shell check the script's syntax.

package peerengine_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// approveWithKeySuffix approves peer for hubs from an offer whose public key carries suffix after it.
// It returns the public key as the offer made it, without the suffix.
func approveWithKeySuffix(t *testing.T, dirs peerengine.Dirs, peer, suffix string, hubs ...string) string {
	t.Helper()
	offer, err := peerengine.ReadOffer(offerToken(t, peer, "home"))
	if err != nil {
		t.Fatalf("ReadOffer(%s) failed: %v", peer, err)
	}
	key := offer.PublicKey
	offer.PublicKey += suffix
	data, err := json.Marshal(offer)
	if err != nil {
		t.Fatal(err)
	}
	token := "lympeer1." + base64.RawURLEncoding.EncodeToString(data)
	if _, _, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: "home", Peer: peer, Token: token, Hubs: hubs, FarmUser: true,
	}); err != nil {
		t.Fatalf("Approve(%s) failed: %v", peer, err)
	}
	return key
}

func TestPeerSetupScriptHoldsEachPeerToItsForcedCommandAndPorts(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	dirs := machineDirs(t, trustedSeed, true)
	// The quote in the path pins the quoting of a word the script runs as root.
	dirs.Lym = "/opt/operator's/lym"
	if _, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{
		Machine: "home", Peer: "alpha", SSH: "ssh://lymfarm@home.lan:2222", Mode: peerengine.ModeFarmUser, FarmUser: true,
	}); err != nil {
		t.Fatalf("MakeOffer() failed: %v", err)
	}
	alphaKey := approveWithKeySuffix(t, dirs, "alpha", "", hubOne, hubTwo)
	betaKey := approveWithKeySuffix(t, dirs, "beta", ` evil" command="/bin/sh -c x"`+"\nssh-ed25519 AAAAsecond")

	scriptPath := dirs.SetupScriptPath()
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("the peer setup script is not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("script mode = %v; want 0600", info.Mode().Perm())
	}
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	wantPolicy := `{
  "serving_off": false,
  "peers": [
    {
      "name": "alpha",
      "hubs": [
        {
          "origin": "git@example.com:org/one.git",
          "port": 42100
        },
        {
          "origin": "git@example.com:org/two.git",
          "port": 42101
        }
      ],
      "slots": 1
    },
    {
      "name": "beta",
      "hubs": [],
      "slots": 1
    }
  ]
}`
	wants := []string{
		"revision=3\n",
		`restrict,port-forwarding,permitlisten="localhost:42100",permitlisten="localhost:42101",` +
			`command="/usr/local/lib/lymfarm/login alpha" ` + alphaKey + " lym-peer-alpha\n",
		`restrict,command="/usr/local/lib/lymfarm/login beta" ` + betaKey + " lym-peer-beta\n",
		"install -d -o root -g root -m 0755 /usr/local/lib/lymfarm\n",
		"chown root:root \"$file\"\nchmod 0755 \"$file\"\nmv -f \"$file\" /usr/local/lib/lymfarm/login\n",
		"Port 2222\nPermitRootLogin no\nGatewayPorts no\nAllowTcpForwarding remote\nAllowStreamLocalForwarding no\n" +
			"ClientAliveInterval 15\nClientAliveCountMax 3\n",
		"'" + wantPolicy + "'",
		fmt.Sprintf("install -d -m 0755 -o %d -g %d /var/lib/lymfarm-policy\n", os.Getuid(), os.Getgid()),
		"install -d -m 0755 -o lymfarm -g lymfarm /var/lib/lymfarm-status\n",
		"mv -f \"$file\" /var/lib/lymfarm-policy/setup-applied\n",
		"< '/opt/operator'\\''s/lym'\n",
	}
	for _, want := range wants {
		if !strings.Contains(script, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
	for _, unwanted := range []string{"evil", "/bin/sh -c x", "AAAAsecond"} {
		if strings.Contains(script, unwanted) {
			t.Errorf("the script holds %q from a peer's offer; want the key's type and data alone", unwanted)
		}
	}

	if out, err := exec.Command("sh", "-n", scriptPath).CombinedOutput(); err != nil {
		t.Errorf("sh -n rejects the script: %v\n%s", err, out)
	}
}
