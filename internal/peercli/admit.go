// admit.go runs `lym peer admit`, the far end of a join over SSH.
// It also holds the joining end's session to it and the lines the two ends speak.

package peercli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/spawn"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// admissionReap bounds the wait for what an ended ssh session leaves holding its output.
	admissionReap = 5 * time.Second
	// commandNotFound is the exit code of a shell that finds no program of the name it is given.
	commandNotFound = 127
)

// shellWord matches a machine name that stands unquoted in the command a remote shell runs.
var shellWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// errNoAnswer says the other end closed the session before it sent its next line.
var errNoAnswer = errors.New("the other end closed the session before it answered")

// sshAdmission is the joining end's session with the machine it asks to admit it.
type sshAdmission interface {
	// Offer returns what the other machine says of itself, which it sends before it records anything.
	Offer() (peerengine.Offer, error)
	// Admit sends token, what this machine says of itself,
	// and sending it is the operator's yes.
	// It returns the key the other machine keeps for this one once it has recorded it.
	Admit(token string) (publicKey string, err error)
	// HostKey returns the fingerprint of the ed25519 host key the operator confirmed for this session.
	// It is empty when the machine showed a key of another kind.
	HostKey() (fingerprint string, err error)
	// KeepHostKey moves the host key the operator confirmed for this session to path.
	// An ed25519 key then stands for the machine at any address.
	KeepHostKey(path string) error
	// Close ends the session;
	// with no Admit the other machine records nothing.
	io.Closer
}

// admitLine is one line of the session between the two ends of a join over SSH.
type admitLine struct {
	// Offer is the token of what the sending machine says of itself.
	Offer string `json:"offer,omitempty"`
	// Done says the other machine recorded the joining one,
	// and PublicKey is the key it keeps for it.
	Done      bool   `json:"done,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	// Error is the other machine's refusal.
	Error string `json:"error,omitempty"`
}

// writeAdmitLine writes line to out.
func writeAdmitLine(out io.Writer, line admitLine) error {
	return json.NewEncoder(out).Encode(line)
}

// readAdmitLine returns the next line of in that opens a JSON object, past whatever else a login shell printed.
func readAdmitLine(in *bufio.Reader) (admitLine, error) {
	for {
		text, err := in.ReadString('\n')
		if trimmed := strings.TrimSpace(text); strings.HasPrefix(trimmed, "{") {
			var line admitLine
			if err := json.Unmarshal([]byte(trimmed), &line); err != nil {
				return admitLine{}, fmt.Errorf("decode the other end's line: %w", err)
			}
			return line, nil
		}
		if errors.Is(err, io.EOF) {
			return admitLine{}, errNoAnswer
		}
		if err != nil {
			return admitLine{}, fmt.Errorf("read the other end's line: %w", err)
		}
	}
}

// lineAdmission is the joining end of the lines, over the streams of a session with the other machine.
type lineAdmission struct {
	out io.Writer
	in  *bufio.Reader
}

// answer returns the other machine's next line, and its refusal as an error.
func (a lineAdmission) answer() (admitLine, error) {
	line, err := readAdmitLine(a.in)
	if err == nil && line.Error != "" {
		return admitLine{}, fmt.Errorf("the other machine refused: %s", line.Error)
	}
	return line, err
}

// Offer implements sshAdmission.
func (a lineAdmission) Offer() (peerengine.Offer, error) {
	line, err := a.answer()
	if err != nil {
		return peerengine.Offer{}, err
	}
	return peerengine.ReadOffer(line.Offer)
}

// Admit implements sshAdmission.
func (a lineAdmission) Admit(token string) (string, error) {
	if err := writeAdmitLine(a.out, admitLine{Offer: token}); err != nil {
		return "", fmt.Errorf("send the yes to the other machine: %w", err)
	}
	line, err := a.answer()
	if err != nil {
		return "", err
	}
	if !line.Done {
		return "", errors.New("the other machine did not say it recorded this one")
	}
	return line.PublicKey, nil
}

// sessionHostKeys is the path of the known-hosts file of one session, which holds the host key the operator confirmed.
type sessionHostKeys string

// anyHost returns the known-hosts line that takes hostKey, an authorized-keys line, for a machine at any address.
func anyHost(hostKey string) string { return "* " + hostKey + "\n" }

// HostKey implements sshAdmission.
func (k sessionHostKeys) HostKey() (string, error) {
	known, err := os.ReadFile(string(k))
	if err != nil {
		return "", fmt.Errorf("read the known-hosts file of the session: %w", err)
	}
	_, fingerprint, err := peerservice.ConfirmedHostKey(known)
	return fingerprint, err
}

// KeepHostKey implements sshAdmission.
func (k sessionHostKeys) KeepHostKey(path string) error {
	known, err := os.ReadFile(string(k))
	if err != nil {
		return fmt.Errorf("read the known-hosts file of the session: %w", err)
	}
	hostKey, _, err := peerservice.ConfirmedHostKey(known)
	if err != nil {
		return err
	}
	if hostKey != "" {
		if err := os.WriteFile(string(k), []byte(anyHost(hostKey)), 0o600); err != nil {
			return fmt.Errorf("write the known-hosts file of the session: %w", err)
		}
	}
	return os.Rename(string(k), path)
}

// processAdmission is a session with the other machine through one ssh process.
type processAdmission struct {
	lineAdmission
	sessionHostKeys
	command *exec.Cmd
	stdin   io.Closer
	ended   bool
}

// sshLogin is where a join over SSH logs in.
type sshLogin struct {
	destination string
	// hostKey is the host key the operator confirmed, as an authorized-keys line, and empty for one ssh asks about.
	hostKey string
	// fingerprint is that of the confirmed ed25519 host key, empty until the session has shown one.
	fingerprint string
}

// link returns the link a peer reached by the login takes.
func (l sshLogin) link() peerengine.SSHLink {
	return peerengine.SSHLink{Destination: l.destination, HostKey: l.fingerprint}
}

// openAdmission logs in by login as the operator and runs the far end of the join there for machine.
// The login uses the operator's own SSH config, agent and prompts.
// It takes the host key of login alone.
// For a login with none, ssh shows the host key and asks the operator to confirm it.
// It asks also when the operator's own files hold the key.
func openAdmission(ctx context.Context, dirs peerengine.Dirs, login sshLogin, machine string) (sshAdmission, error) {
	if !shellWord.MatchString(machine) {
		return nil, fmt.Errorf("this machine's name %q holds a character a remote shell reads; "+
			"way forward: set a name of letters, digits, dots, hyphens and underscores with lym machine name <name>", machine)
	}
	peersDir := filepath.Join(dirs.State, netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, 0o700); err != nil {
		return nil, fmt.Errorf("make the peers directory: %w", err)
	}
	hostKeys, err := os.CreateTemp(peersDir, "."+netdirs.PeerHostKeyPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("make the known-hosts file of the session: %w", err)
	}
	checking := "ask"
	if login.hostKey != "" {
		checking = "yes"
		_, err = hostKeys.WriteString(anyHost(login.hostKey))
	}
	if err := errors.Join(err, hostKeys.Close()); err != nil {
		return nil, errors.Join(fmt.Errorf("make the known-hosts file of the session: %w", err), os.Remove(hostKeys.Name()))
	}
	command := spawn.Command(ctx, "ssh",
		"-o", "StrictHostKeyChecking="+checking, "-o", `UserKnownHostsFile="`+hostKeys.Name()+`"`,
		"-o", "GlobalKnownHostsFile=/dev/null", "-o", "ControlPath=none",
		"--", login.destination, `exec "$SHELL" -lc 'lym peer admit `+machine+`'`)
	command.Stderr = os.Stderr
	command.WaitDelay = admissionReap
	session := &processAdmission{command: command, sessionHostKeys: sessionHostKeys(hostKeys.Name())}
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the input of the ssh session: %w", err), os.Remove(hostKeys.Name()))
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the output of the ssh session: %w", err), os.Remove(hostKeys.Name()))
	}
	logger.FlushWarnings()
	if err := spawn.Start(command, "the ssh session of a join"); err != nil {
		return nil, errors.Join(fmt.Errorf("start ssh to %s: %w", login.destination, err), os.Remove(hostKeys.Name()))
	}
	session.stdin = stdin
	session.lineAdmission = lineAdmission{out: stdin, in: bufio.NewReader(stdout)}
	return session, nil
}

// Offer implements sshAdmission, and says why a session that sent nothing ended.
func (a *processAdmission) Offer() (peerengine.Offer, error) {
	offer, err := a.lineAdmission.Offer()
	if !errors.Is(err, errNoAnswer) {
		return offer, err
	}
	ended := a.end()
	var exit *exec.ExitError
	if errors.As(ended, &exit) && exit.ExitCode() == commandNotFound {
		return offer, errors.New("that machine finds no lym; way forward: install lym there and run `lym peer join` on it, " +
			"from a shell outside any lym session, then this join again")
	}
	return offer, fmt.Errorf("the ssh session ended before the other machine answered (%v); "+
		"way forward: fix what ssh printed, then this join again", ended)
}

// end closes the session's input and returns what its process ended with, once.
func (a *processAdmission) end() error {
	if a.ended {
		return nil
	}
	a.ended = true
	_ = a.stdin.Close()
	return a.command.Wait()
}

// Close implements io.Closer.
func (a *processAdmission) Close() error {
	// The other end's exit status says nothing a line did not.
	_ = a.end()
	if err := os.Remove(string(a.sessionHostKeys)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// admissionRefusal returns why the machine called here takes no peer at verdict, with the operator's way forward.
// name is the name of the block for a blocked verdict.
func admissionRefusal(verdict peerengine.LearnVerdict, here, name string) string {
	const operator = "; way forward: the operator, from a shell outside any lym session, runs "
	if verdict == peerengine.LearnFull {
		return here + " holds 64 peers and takes no more" + operator + "`lym peer block <machine>` on " + here +
			", or `lym peer leave` on a machine no longer used"
	}
	return here + " blocks " + name + operator + "`lym peer block " + name + " --remove` on " + here
}

// runAdmit serves the far end of a join that the machine called machine runs over SSH, and returns the exit code.
// It sends what this machine says of itself and reads what the other machine says after its operator's yes.
// Then it records that machine as admitted and answers with the key it keeps for it.
// It also pins that machine's release key when this one trusts none.
// A session that ends with no yes records nothing.
func runAdmit(_ context.Context, in io.Reader, out io.Writer, d deps, machine string) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "admit", refusal)
	}
	if _, connection := d.sshSession(); connection == "" {
		return outputErr(out, "admit", "this verb answers an SSH login, and this process is in none; "+
			"way forward: run `lym peer join --ssh <destination>` on the other machine, from a shell outside any lym session")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "admit", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "admit", err.Error())
	}
	self, err := d.machine()
	if err != nil {
		return outputErr(out, "admit", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	switch {
	case !record.Joined:
		return outputErr(out, "admit", self+" has not joined; way forward: the operator runs `lym peer join` on "+self+
			" from a shell outside any lym session, then the join over SSH again")
	case machine == self:
		return outputErr(out, "admit", "both machines are called "+self+"; way forward: "+renameWayForward)
	case slices.ContainsFunc(record.Blocked, func(held peerengine.BlockedPeer) bool { return held.Name == machine }):
		return outputErr(out, "admit", admissionRefusal(peerengine.LearnBlocked, self, machine))
	}
	farmUser := d.farmUser()
	if err := sendOwnWord(out, dirs, peerengine.OfferRequest{
		Machine: self, Peer: machine, Mode: record.ServingMode(farmUser), Send: record.Send, Farms: record.FarmsFor(machine),
	}); err != nil {
		return outputErr(out, "admit", err.Error())
	}

	line, err := readAdmitLine(bufio.NewReader(in))
	if err != nil {
		return outputErr(out, "admit", "no yes came, so nothing was recorded: "+err.Error())
	}
	word, err := peerengine.ReadOffer(line.Offer)
	if err != nil {
		return outputErr(out, "admit", err.Error())
	}
	if word.Machine != machine {
		return outputErr(out, "admit", fmt.Sprintf("the login asked to admit %s and names %s; way forward: run the join again",
			machine, word.Machine))
	}
	key, refusal := recordAdmitted(dirs, self, word, farmUser)
	if refusal != "" {
		return outputErr(out, "admit", refusal)
	}
	if err := writeAdmitLine(out, admitLine{Done: true, PublicKey: key}); err != nil {
		return outputErr(out, "admit", "the peer is recorded, and the answer was not sent: "+err.Error())
	}
	return 0
}

// sendOwnWord writes to out the line of what this machine says of itself as request names.
func sendOwnWord(out io.Writer, dirs peerengine.Dirs, request peerengine.OfferRequest) error {
	word, err := peerengine.BuildOffer(dirs, request)
	if err != nil {
		return err
	}
	token, err := peerengine.EncodeOffer(word)
	if err != nil {
		return err
	}
	return writeAdmitLine(out, admitLine{Offer: token})
}

// recordAdmitted records the machine that says word of itself as one that logs in here, on the machine called self.
// It pins that machine's release key when this one trusts none.
// It returns the key this machine keeps for it, or the refusal.
func recordAdmitted(dirs peerengine.Dirs, self string, word peerengine.Offer, farmUser bool) (key, refusal string) {
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return "", err.Error()
	}
	// The key is read before the record takes a new name, which moves it and leaves its content.
	own, err := peerengine.BuildOffer(dirs, peerengine.OfferRequest{Machine: self, Peer: record.KeyName(word.PublicKey, word.Machine)})
	if err != nil {
		return "", err.Error()
	}
	learned, err := peerengine.AdmitPeer(dirs, word, peerengine.SSHLink{Admitted: true}, farmUser)
	if err != nil {
		return "", err.Error() + "; way forward: fix what it names, then run the join again"
	}
	if learned.Verdict != peerengine.LearnAdmitted {
		return "", admissionRefusal(learned.Verdict, self, learned.Name)
	}
	_, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return "", "the peer is recorded, and the release key this machine trusts was not read: " + err.Error()
	}
	if !trusting && word.ReleaseKey != "" {
		if err := peerengine.PinReleaseKey(dirs, word.Machine, word.ReleaseKey); err != nil {
			return "", "the peer is recorded, and pinning the release key failed: " + err.Error()
		}
	}
	return own.PublicKey, ""
}
