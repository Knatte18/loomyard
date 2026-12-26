// messages.go declares the frame types and the frozen messages, whose JSON field names never change.

package farmwire

import (
	"crypto/ed25519"
	"slices"
	"time"
)

// ProtocolVersion is the version of the protocol past its frozen part.
const ProtocolVersion = 18

// HandshakeVersion is the version of the frozen part: the handshake and the messages of a fixed shape.
const HandshakeVersion = 1

// MaxChunkBytes caps the piece of a binary or of a results file that one chunk carries.
const MaxChunkBytes = 32 << 10

// MaxReleasePartBytes is the largest part of a release a caller takes.
const MaxReleasePartBytes = 512 << 20

// MaxResultsFileBytes is the largest results file a farm sends back.
// The file can pass the cap on a frame body,
// so it travels in chunks, not in the run's result.
const MaxResultsFileBytes = 32 << 20

// MaxWrittenBytes is the most bytes of the files a run's commands wrote in its tree that a farm sends back.
// The files travel in chunks, not in the run's result.
const MaxWrittenBytes = 32 << 20

// UpdateProbeBound bounds a probe of a new binary before it replaces an installed one.
const UpdateProbeBound = 2 * time.Minute

// The names of the parts of a release.
const (
	ReleasePartLym    = "lym"
	ReleasePartPlugin = "plugin"
)

// FrameType says what a frame's body holds.
// The types from 64 up are left to the consumers of a link, which the protocol never numbers itself.
type FrameType byte

// The frame types.
// Their values travel on the wire and never change.
// The numbers 2 and 24 stay taken by frames that no build sends any more.
const (
	FrameHello         FrameType = 1
	FrameHeartbeat     FrameType = 3
	FrameUpdateRequest FrameType = 4
	FrameUpdateChunk   FrameType = 5
	FrameRunData       FrameType = 6
	FrameRunEnd        FrameType = 7
	// FrameLeaseRequest and FrameRunCancel go from caller to farm, as does FrameRunStart.
	// FrameLeaseAnswer and FrameQueueReport go from farm to caller.
	FrameLeaseRequest FrameType = 8
	FrameLeaseAnswer  FrameType = 9
	FrameRunCancel    FrameType = 10
	FrameQueueReport  FrameType = 11
	FrameRunStart     FrameType = 12
	// FrameProvision, FrameToolchainData and FrameToolchainEnd go from caller to farm.
	// FrameProvisionState goes from farm to caller.
	// They carry no run id.
	FrameProvision      FrameType = 13
	FrameToolchainData  FrameType = 14
	FrameToolchainEnd   FrameType = 15
	FrameProvisionState FrameType = 16
	// FrameResultsChunk goes from farm to caller, with the run's id, ahead of the run's end frame.
	FrameResultsChunk FrameType = 17
	// FrameReleaseOffer and FrameReleaseChunk go from farm to caller, and FrameReleaseFetch from caller to farm.
	// They carry no run id.
	FrameReleaseOffer FrameType = 18
	FrameReleaseFetch FrameType = 19
	FrameReleaseChunk FrameType = 20
	// FrameReleaseHeld, FrameReleasePush and FrameReleasePushChunk go from caller to farm.
	// They carry no run id.
	FrameReleaseHeld      FrameType = 21
	FrameReleasePush      FrameType = 22
	FrameReleasePushChunk FrameType = 23
	// FramePeerHello's number stays taken: the hellos of two peer services travel in their handshake, in no frame.
	FramePeerHello FrameType = 25
	// FramePeerOffer carries the offer exchange of two peer services, in both directions, and carries no run id.
	FramePeerOffer FrameType = 26
	// FramePeerLink carries what each side of a link says about itself, in both directions, and carries no run id.
	FramePeerLink FrameType = 27
	// FramePeerMail carries one letter between the orchs of two machines over a link, and FramePeerMailAck its answer.
	// Each goes in both directions, only to a side whose PeerLink says it takes mail, and carries no run id.
	FramePeerMail    FrameType = 28
	FramePeerMailAck FrameType = 29
	// FrameWrittenChunk goes from farm to caller, with the run's id, ahead of the run's end frame.
	FrameWrittenChunk FrameType = 30
	// FramePeerVerdict carries each peer service's PeerVerdict, in both directions, and carries no run id.
	FramePeerVerdict FrameType = 31
	// FramePeerFarmRequest carries a PeerFarmRequest over a link, from the machine that sends runs to the one that farms.
	// It goes only to a side whose PeerLink says it farms, and carries no run id.
	FramePeerFarmRequest FrameType = 32
	// FramePeerFarmData carries a piece of a farm connection's bytes between two peer services, in both directions.
	// Its body is the bytes as they are,
	// and it carries no run id.
	FramePeerFarmData FrameType = 33
	// FrameRunHold is a SocketMessage kind alone, which crosses no farm connection.
	// It asks a listener to start no new run,
	// and the listener's answers carry it too.
	FrameRunHold FrameType = 34
	// FramePeerIntroductions carries PeerIntroductions over a link, from a relay to a machine it is linked with.
	// FramePeerIntroductionKeys carries that machine's own keys back in the same form.
	// Both go only to a side whose PeerLink says it takes relayed connections, and carry no run id.
	FramePeerIntroductions    FrameType = 35
	FramePeerIntroductionKeys FrameType = 36
	// FramePeerRelayRequest carries a PeerRelay over a link, to the side that alone holds a login between the two.
	// It goes only to a side whose PeerLink says it takes relayed connections, and carries no run id.
	FramePeerRelayRequest FrameType = 37
	// FramePeerRelayData carries a piece of a relayed connection's bytes between a relay and one end, in both directions.
	// Its body is the bytes as they are,
	// and it carries no run id.
	FramePeerRelayData FrameType = 38
)

// Hello is the farm's first message after the proofs: what it runs and what it offers.
// A later build may append fields, which an earlier end ignores;
// it never renames or drops one.
type Hello struct {
	// BuildID is the SHA-256 of the farm server's own binary, in hex.
	BuildID  string `json:"build_id"`
	Protocol int    `json:"protocol_version"`
	// Slots is the farm's pool of run slots when it says Hello, 0 while it holds no peer.
	Slots   int    `json:"slots"`
	Machine string `json:"machine"`
	// PeerName is the caller's name for the farm machine, as the pairing the server serves under names it.
	PeerName string `json:"peer_name,omitempty"`
	// GoVersions are the Go versions the farm holds, as `go env GOVERSION` prints them.
	GoVersions []string `json:"go_versions"`
	// Git and Tmux are the lines `git --version` and `tmux -V` print on the farm, empty when the tool does not run.
	Git  string `json:"git_version"`
	Tmux string `json:"tmux_version"`
	// Packages are the OS packages the farm has installed of those its caller asked for on an earlier connection.
	// Those include its language's own.
	Packages []string `json:"packages"`
	// Threads is the farm machine's hardware thread count; 0 from a farm of a build that names none.
	Threads int `json:"threads"`
	// Toolchains are the toolchains the farm holds, of every language it runs; none from a farm of a build that names none.
	Toolchains []Toolchain `json:"toolchains"`
	// ReleaseRunning is the serial of the release the farm runs, 0 for none.
	ReleaseRunning uint64 `json:"release_running,omitempty"`
	// ReleasePending is the serial of a release the farm holds to run next, 0 for none.
	ReleasePending uint64 `json:"release_pending,omitempty"`
	// ReleaseRefused are the serials of the releases the farm refused.
	ReleaseRefused []uint64 `json:"release_refused,omitempty"`
	// Releases says the farm takes releases, so its caller reports the release it holds and sends no update.
	Releases bool `json:"releases,omitempty"`
	// ReleasePin is the release key the farm's machine trusts, in standard base64, and ReleasePinMachine that machine.
	// Both are empty while the farm holds no pin.
	ReleasePin        string `json:"release_pin,omitempty"`
	ReleasePinMachine string `json:"release_pin_machine,omitempty"`
	// ReleaseRefusals are the refused releases whose serial is above the running one.
	ReleaseRefusals []ReleaseRefusal `json:"release_refusals,omitempty"`
	// Languages are the languages the farm runs; none from a farm of a build that names none.
	Languages []Language `json:"languages,omitempty"`
}

// Serves reports whether the farm may be handed a toolchain of language:
// it names that language among those it runs, or names none.
func (h Hello) Serves(language Language) bool {
	return len(h.Languages) == 0 || slices.Contains(h.Languages, language)
}

// ReleaseRefusal is one release the farm refused.
type ReleaseRefusal struct {
	Serial uint64 `json:"serial"`
	// Build is the SHA-256 of the release's lym binary, in hex.
	Build string `json:"build"`
	// Cause says why the farm refused it.
	Cause string `json:"cause"`
}

// UpdateRequest asks for the farm server binary with the SHA-256 it names, in hex.
type UpdateRequest struct {
	SHA256 string `json:"sha256"`
}

// UpdateChunk carries one piece of a requested binary, of at most MaxChunkBytes.
type UpdateChunk struct {
	// Offset is where Data starts in the binary.
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	// Last marks the binary's final piece.
	Last bool `json:"last"`
}

// ResultsChunk carries one piece of a run's results file, of at most MaxChunkBytes.
// A file of no bytes travels as one chunk with no data and Last set.
type ResultsChunk struct {
	// Offset is where Data starts in the file.
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	// Last marks the file's final piece.
	Last bool `json:"last"`
}

// ReleaseOffer offers the caller a signed release.
type ReleaseOffer struct {
	// Manifest is the release manifest's encoded bytes.
	Manifest []byte `json:"manifest"`
	// Signature is the signature over exactly those bytes.
	Signature []byte `json:"signature"`
}

// ReleaseFetch asks for the parts of the release with the serial it names: an offered release, or the one the farm runs.
type ReleaseFetch struct {
	Serial uint64 `json:"serial"`
}

// ReleaseChunk carries one piece of a part of a fetched release, of at most MaxChunkBytes.
type ReleaseChunk struct {
	// Part is one of the ReleasePart names.
	Part string `json:"part"`
	// Offset is where Data starts in the part.
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	// Last marks the part's final piece.
	Last bool `json:"last"`
}

// ReleaseHeld tells the farm which verified release the caller's machine holds.
type ReleaseHeld struct {
	// Machine is the caller's machine name.
	Machine string `json:"machine"`
	// PublicKey is the release key the machine trusts, in standard base64, empty for a machine that is not linked.
	PublicKey string `json:"public_key"`
	// Serial is the serial of the verified release the machine holds, 0 for none.
	Serial uint64 `json:"serial"`
}

// ReleasePush opens the caller's send of a whole signed release, whose parts follow it.
type ReleasePush struct {
	// Manifest is the release manifest's encoded bytes.
	Manifest []byte `json:"manifest"`
	// Signature is the signature over exactly those bytes.
	Signature []byte `json:"signature"`
}

// PeerHello is the first message each end of a peer connection sends.
type PeerHello struct {
	// Machine is the sender's machine name.
	Machine string `json:"machine"`
	// Share is the sender's fresh X25519 public share.
	Share []byte `json:"share"`
	// Asking, set by a dialling end alone, asks for the answering end's keys and ends the connection there.
	Asking bool `json:"asking,omitempty"`
	// PublicKey is the answering end's public key for the machine that dialled.
	PublicKey ed25519.PublicKey `json:"public_key,omitempty"`
	// ReleaseKey is the release key the answering end trusts, in standard base64, empty when it trusts none.
	ReleaseKey string `json:"release_key,omitempty"`
}

// PeerOffer carries what the sender says of itself, as a token, on a link.
type PeerOffer struct {
	Token string `json:"token"`
}

// PeerLink is what each side of a link says about itself, after the tokens and again on the open link.
type PeerLink struct {
	// ReleaseRunning is the serial of the release the sender's release directory holds, 0 for none.
	ReleaseRunning uint64 `json:"release_running"`
	// ReleaseRefused is the serial the sender recorded as refused, 0 for none.
	ReleaseRefused uint64 `json:"release_refused"`
	// ReleaseKey is the release key whose releases the sender installs, in standard base64, empty when it installs none.
	ReleaseKey string `json:"release_key"`
	// Mail says the sender takes letters on the link and answers each.
	// A side that never sets it ends a link that carries it a letter, so no letter goes to such a side.
	Mail bool `json:"mail,omitempty"`
	// Farms says the sender hands farm connections to a farm server of its machine.
	// A side that never sets it ends a link that carries it a FramePeerFarmRequest, so none goes to such a side.
	Farms bool `json:"farms,omitempty"`
	// Relayed says the sender takes introductions and relayed connections.
	// A side that never sets it ends a link that carries it a frame of either, so none goes to such a side.
	Relayed bool `json:"relayed,omitempty"`
}

// PeerIntroductions is everything its sender says of the machines a relay brings together.
// It replaces what the sender said before.
type PeerIntroductions struct {
	Machines []PeerIntroduction `json:"machines"`
}

// PeerIntroduction names one machine a relay reaches.
type PeerIntroduction struct {
	// Machine is the machine's name.
	Machine string `json:"machine"`
	// PublicKey is, from a relay, the key the machine uses toward the receiver, empty until the machine has said.
	// From the receiver it is the key the receiver uses toward the machine.
	PublicKey string `json:"public_key,omitempty"`
	// Sends and Farms are the role the machine has, as the relay knows it.
	Sends bool `json:"sends,omitempty"`
	Farms bool `json:"farms,omitempty"`
}

// PeerRelay names the relayed connection that a connection between a relay and one of its two ends carries.
type PeerRelay struct {
	// Machine is the end at the far side of the relay.
	Machine string `json:"machine"`
	// FromRelay says the relay brings a connection of Machine,
	// and otherwise an end asks the relay to carry one to it.
	FromRelay bool `json:"from_relay,omitempty"`
	// Request is what the FramePeerRelayRequest named that this connection answers, empty on one that answers none.
	Request string `json:"request,omitempty"`
}

// PeerFarm names the farm connection that a connection between two peer services is.
type PeerFarm struct {
	// Origin is the origin repository of the hub the connection is for.
	Origin string `json:"origin"`
	// Hub is the hub's short name, which tells apart two hubs of one origin.
	Hub string `json:"hub"`
	// FromFarm says the dialling side holds the farm server,
	// and otherwise it holds the hub's listener.
	FromFarm bool `json:"from_farm,omitempty"`
}

// PeerFarmRequest hands the machine that farms the pairing of one hub, for the farm connection to come.
type PeerFarmRequest struct {
	Pairing Pairing `json:"pairing"`
	// Dial asks the receiver to open the farm connection, since it alone holds a login between the two machines.
	Dial bool `json:"dial,omitempty"`
}

// PeerMail is one letter from an orch of the sending machine to an orch of the receiving one.
type PeerMail struct {
	// From is the sending orch's name without a machine, and ID the id the sending hub gave the letter.
	// The two name the letter on the link.
	From string `json:"from"`
	ID   int64  `json:"id"`
	// To is the receiving orch's name without a machine.
	To string `json:"to"`
	// ReplyTo is the receiving hub's id of the letter this one answers, 0 for none.
	ReplyTo int64 `json:"reply_to,omitempty"`
	// DeliveredTo names the orch of the sending machine that the answered letter was delivered to.
	// Only a reply from an orch that letter was forwarded to sets it.
	DeliveredTo string `json:"delivered_to,omitempty"`
	Body        string `json:"body"`
	// Posted is when the sending orch posted the letter.
	Posted time.Time `json:"posted"`
}

// PeerMailAck answers the letter From and ID name: the receiving hub took it, or refused it for good.
type PeerMailAck struct {
	From string `json:"from"`
	ID   int64  `json:"id"`
	// Refusal is the receiving hub's refusal, empty when it took the letter.
	Refusal string `json:"refusal,omitempty"`
}
