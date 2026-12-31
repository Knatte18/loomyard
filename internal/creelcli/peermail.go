// peermail.go carries creel's mail across machines.
// It takes, settles and delivers that mail on each hub's daemon as the hub's peer program.

package creelcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerservice"
)

var _ peerservice.MachineMail = PeerMail{}

// PeerMail is the machine mail over the creel daemons of this machine's live hubs.
// It signs as each hub's peer program, `<shortname>:PEER`, and calls only a daemon that runs, starting none.
type PeerMail struct {
	// State returns the per-user state directory that holds the records of hubs; nil means the client seam's.
	State func() (string, error)
}

// records opens the records of hubs of m's state directory.
func (m PeerMail) records() (hubregistry.Records, error) {
	if m.State == nil {
		return openRecords()
	}
	dir, err := m.State()
	if err != nil {
		return hubregistry.Records{}, err
	}
	return hubregistry.Open(dir)
}

// peerClient returns a client of the daemon of the hub at hubPath that signs as the hub's peer program.
// The client starts no daemon.
func peerClient(hubPath string) (*GoClient, error) {
	geometry, _, err := hubGeometry(hubPath)
	if err != nil {
		return nil, err
	}
	claim, err := programClaim("", creelengine.PeerProgram)(geometry.Shortname)
	if err != nil {
		return nil, err
	}
	client := creelengine.NewClient(geometry, claim, nil, seam.clock)
	return &GoClient{client: client, shortname: geometry.Shortname, journalDir: geometry.JournalDir}, nil
}

// Outbound returns the letters to orchs of peer from the pending machine mail of each live hub whose daemon runs.
// A hub whose daemon gives no answer is left out, and does not fail the call.
// So is every hub that shares its shortname with another, since its letters could not be settled.
func (m PeerMail) Outbound(peer string) ([]farmwire.PeerMail, error) {
	records, err := m.records()
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, err
	}
	hubsOf := map[string]int{}
	for _, entry := range entries {
		hubsOf[entry.Shortname]++
	}
	var letters []farmwire.PeerMail
	for _, entry := range entries {
		if hubsOf[entry.Shortname] > 1 {
			logger.Debug("creel peer mail: a hub shares its shortname with another, so its mail is not handed out", "hub", entry.HubPath, "shortname", entry.Shortname)
			continue
		}
		client, err := peerClient(entry.HubPath)
		if err != nil {
			logger.Debug("creel peer mail: a hub's daemon is not reached", "hub", entry.HubPath, "error", err)
			continue
		}
		taken, err := client.TakeMachine()
		if err != nil {
			logger.Debug("creel peer mail: a hub's daemon hands out no machine mail", "hub", entry.HubPath, "error", err)
			continue
		}
		for _, message := range taken {
			if message.ReceivingMachine != peer {
				continue
			}
			address, err := agentname.ParseMachineAddress(message.To, nil, machinename.CheckName)
			if err != nil {
				logger.Warn("creel peer mail: a message names no orch of another machine", "hub", entry.HubPath, "id", message.ID, "error", err)
				continue
			}
			letters = append(letters, farmwire.PeerMail{
				From: message.From, ID: message.ID, To: address.Name.String(), ReplyTo: message.ReplyTo,
				DeliveredTo: message.DeliveredTo, Body: message.Body, Posted: message.Posted,
			})
		}
	}
	return letters, nil
}

// Settle settles the letter delivered on the daemon of the hub of its sending orch.
// A letter the peer refused is returned to its sender, with the refusal as the reason and marked as a peer refusal.
// Any error from the daemon is returned.
func (m PeerMail) Settle(_ string, letter farmwire.PeerMail, refusal string) error {
	name, err := agentname.Parse(letter.From)
	if err != nil {
		return fmt.Errorf("creel peer mail: the letter's sender %q is no agent name: %w", letter.From, err)
	}
	records, err := m.records()
	if err != nil {
		return err
	}
	hubPath, err := records.Lookup(name.Shortname)
	if err != nil {
		return err
	}
	client, err := peerClient(hubPath)
	if err != nil {
		return err
	}
	if refusal == "" {
		return client.SettleMachineDelivered(letter.ID, "")
	}
	return client.SettleMachineReturned(letter.ID, creelengine.MachinePeerRefused+": "+refusal)
}

// Deliver delivers the letter from the orch of machine peer it names to the orch it is addressed to on this machine.
// It returns the refusal text when the letter itself is at fault, and an empty string when the letter is delivered.
// Any other failure, which may pass, is returned as the error.
// trustOrch is passed on with the letter.
func (m PeerMail) Deliver(peer string, trustOrch bool, letter farmwire.PeerMail) (string, error) {
	name, err := agentname.Parse(letter.To)
	if err != nil {
		return fmt.Sprintf("creel: %s is no agent name, so no hub of this machine takes it: %v", letter.To, err), nil
	}
	records, err := m.records()
	if err != nil {
		return "", err
	}
	if _, err := records.Live(); err != nil {
		return "", err
	}
	hubPath, err := records.Lookup(name.Shortname)
	if err != nil {
		return "", err
	}
	client, err := peerClient(hubPath)
	if err != nil {
		return "", err
	}
	_, err = client.DeliverMachine(creelengine.MachineMail{
		Sender: agentname.FormatMachineAddress(peer, letter.From), Receiver: letter.To, SendingID: letter.ID,
		ReplyTo: letter.ReplyTo, DeliveredTo: letter.DeliveredTo, Body: letter.Body, Posted: letter.Posted,
		TrustOrch: trustOrch,
	})
	if errors.Is(err, creelengine.ErrMailRefused) {
		return err.Error(), nil
	}
	return "", err
}
