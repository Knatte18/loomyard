// peermail.go carries creel's mail across machines for the peer service.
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

// PeerMail is the peer service's machine mail over the creel daemons of this machine's live hubs.
// It signs as each hub's peer program, `<shortname>:PEER`, and calls only a daemon that runs, starting none.
// A letter for a hub whose daemon does not run gets no answer, so the link offers it again.
// The Slack relay carries it once its handover passes.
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

// Outbound implements peerservice.MachineMail.
// It takes the pending machine mail of each live hub whose daemon runs, and keeps the letters to orchs of peer.
// A hub whose daemon gives no answer is left out of this round.
func (m PeerMail) Outbound(peer string) ([]farmwire.PeerMail, error) {
	records, err := m.records()
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, err
	}
	var letters []farmwire.PeerMail
	for _, entry := range entries {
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

// Settle implements peerservice.MachineMail.
// It settles the letter delivered on the daemon of the hub of its sending orch.
// When the peer refused it, it returns the letter with a reason MachinePeerRefused leads.
// A daemon that refuses the settle is an error, so the caller can log it.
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

// Deliver implements peerservice.MachineMail.
// It delivers the letter, from the orch of peer it names, to the daemon of the hub of this machine whose orch it is for.
// A receiver that is no agent name is refused, and so is one whose shortname several hubs read.
// So is a letter that daemon refuses.
// trustOrch goes to the daemon with the letter.
// An error is a daemon or a record of hubs that gave no answer, and so is a shortname no live hub reads.
// A hub may be down for a moment, so the letter is offered again.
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
	if errors.Is(err, hubregistry.ErrSharedShortname) {
		return err.Error(), nil
	}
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
	if creelengine.IsDaemonRefusal(err) {
		return err.Error(), nil
	}
	return "", err
}
