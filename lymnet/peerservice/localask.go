// localask.go asks the machines of a local network who they are, and answers a machine that asks.

package peerservice

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

const (
	// AskLocalFor is how long a LocalAsk that names no bound waits for the machine it looks for.
	// A Windows host answers for its WSL distribution only every few seconds.
	AskLocalFor = 10 * time.Second
	// askSettle is how long a LocalAsk that names no such wait still listens once the machine has answered.
	askSettle = time.Second
	// answersPerSecond is the most questions a machine answers in a second.
	answersPerSecond = 16
)

// LocalAsker asks the machines of the local networks this machine is on.
type LocalAsker interface {
	// Ask sends question to each local network, again and again, until ctx ends.
	// It hands each packet that answers to take, possibly several at once, and calls take no more once it has returned.
	// Its error says why it could ask on no network.
	Ask(ctx context.Context, question []byte, take func(LocalPacket)) error
}

// LocalAsk looks for a machine on the local networks by asking for it.
// It needs no join of this machine, and says nothing of it but its address.
type LocalAsk struct {
	Network LocalAsker
	// Machine is this machine's name, which is never found.
	Machine string
	// Within bounds the whole wait, and 0 means AskLocalFor.
	Within time.Duration
	// Settle is how long other answers are still taken once the machine has answered, and 0 means a second.
	Settle time.Duration
}

// Find returns the joined machines that answered by the time the machine called name had, or by the end of the wait.
// Nothing proves an answer, just as nothing proves an announcement.
// A name that several host keys claim has one entry for each.
func (a LocalAsk) Find(ctx context.Context, name string) ([]LocalMachine, error) {
	asking, stop := context.WithTimeout(ctx, cmp.Or(a.Within, AskLocalFor))
	defer stop()
	var mu sync.Mutex
	var found []LocalMachine
	settling := false
	err := a.Network.Ask(asking, localQuestion(), func(packet LocalPacket) {
		machine, ok := readAnnouncement(packet.From, packet.Content)
		if !ok || machine.Machine == a.Machine {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if len(found) >= heardCap || slices.ContainsFunc(found, func(held LocalMachine) bool {
			return held.Machine == machine.Machine && held.HostKey == machine.HostKey
		}) {
			return
		}
		machine.Heard = time.Now()
		found = append(found, machine)
		if machine.Machine == name && !settling {
			settling = true
			time.AfterFunc(cmp.Or(a.Settle, askSettle), stop)
		}
	})
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return found, ctx.Err()
}

// localQuestion returns the packet that asks the joined machines of a local network to announce themselves to its sender.
func localQuestion() []byte {
	question, err := json.Marshal(announcement{Protocol: netdirs.PeerLocalQuestion})
	if err != nil {
		panic(err)
	}
	return question
}

// isLocalQuestion reports whether packet asks this machine to announce itself to the sender.
func isLocalQuestion(packet []byte) bool {
	var said announcement
	return len(packet) <= announcementCap && json.Unmarshal(packet, &said) == nil && said.Protocol == netdirs.PeerLocalQuestion
}

// answerQuestion answers question with the announcement of this machine, and drops it past the bound of a second.
func (d *Discovery) answerQuestion(question LocalPacket) {
	if question.Answer == nil {
		return
	}
	now := d.nowFunc()()
	d.localMu.Lock()
	if now.Sub(d.answersSince) >= time.Second {
		d.answersSince, d.answers = now, 0
	}
	announced := d.announced
	answers := announced != nil && d.answers < answersPerSecond
	if answers {
		d.answers++
	}
	d.localMu.Unlock()
	if !answers {
		return
	}
	if err := question.Answer(announced); err != nil {
		netlog.Debug("peerservice: a question on the local network was not answered", "from", question.From.String(), "err", err)
	}
}
