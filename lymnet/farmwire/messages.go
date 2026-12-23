// messages.go declares the frame types and the frozen messages, whose JSON field names never change.

package farmwire

import (
	"crypto/ed25519"
	"time"
)

// ProtocolVersion is the version of the protocol past its frozen part.
const ProtocolVersion = 18

// HandshakeVersion is the version of the frozen part: the handshake, a stored pairing and a handoff.
const HandshakeVersion = 1

// MaxChunkBytes caps the piece of a binary one UpdateChunk carries.
// It also caps the piece of a results file one ResultsChunk carries.
const MaxChunkBytes = 32 << 10

// MaxReleasePartBytes is the largest part of a release a caller takes.
const MaxReleasePartBytes = 512 << 20

// MaxResultsFileBytes is the largest results file a farm sends back.
// A frame body is capped at MaxFrameBytes, so the file travels in ResultsChunk frames, not in a RunResult.
const MaxResultsFileBytes = 32 << 20

// MaxWrittenBytes is the most bytes of the files a run's commands wrote in its tree that a farm sends back.
// The files travel in WrittenChunk frames, not in a RunResult.
const MaxWrittenBytes = 32 << 20

// UpdateProbeBound bounds a probe of a new binary before it replaces an installed one.
const UpdateProbeBound = 2 * time.Minute

// The parts of a release, as a ReleaseChunk names them.
const (
	ReleasePartLym    = "lym"
	ReleasePartPlugin = "plugin"
)

// FrameType says what a frame's body holds.
// The types from 64 up are left to the consumers of a link, which the protocol never numbers itself.
type FrameType byte

// The frame types. Their values travel on the wire and never change.
const (
	FrameHello         FrameType = 1
	FrameCandidates    FrameType = 2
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
	// FrameReleaseHeld, FrameReleasePush, FrameReleasePushChunk and FrameRepin go from caller to farm.
	// They carry no run id.
	// FrameRepin is also the kind of a repin request and of its answer on a listener's unix socket.
	FrameReleaseHeld      FrameType = 21
	FrameReleasePush      FrameType = 22
	FrameReleasePushChunk FrameType = 23
	FrameRepin            FrameType = 24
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
)

// Hello is the farm's first message after the proofs: what it runs and what it offers.
// A later build may append fields, which an earlier end ignores; it never renames or drops one.
type Hello struct {
	// BuildID is the SHA-256 of the farm server's own binary, in hex.
	BuildID  string `json:"build_id"`
	Protocol int    `json:"protocol_version"`
	// Slots is the farm's pool of run slots when it says Hello, 0 while it holds no peer.
	Slots   int    `json:"slots"`
	Machine string `json:"machine"`
	// PeerName is the caller's name for the farm machine, as the pairing the server dials under names it.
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
	// ReleasePin is the public key the farm pins, in standard base64, and ReleasePinMachine the machine it came from.
	// Both are empty while the farm holds no pin.
	ReleasePin        string `json:"release_pin,omitempty"`
	ReleasePinMachine string `json:"release_pin_machine,omitempty"`
	// ReleaseRefusals are the refused releases whose serial is above the running one.
	ReleaseRefusals []ReleaseRefusal `json:"release_refusals,omitempty"`
}

// ReleaseRefusal is one release the farm refused.
type ReleaseRefusal struct {
	Serial uint64 `json:"serial"`
	// Build is the SHA-256 of the release's lym binary, in hex.
	Build string `json:"build"`
	// Cause says why the farm refused it.
	Cause string `json:"cause"`
}

// Candidates is the list of addresses the farm may dial the caller at.
type Candidates struct {
	Addresses []string `json:"addresses"`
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

// Repin asks the farm to replace the release key it pins.
type Repin struct {
	// Machine is the name of the machine that asks.
	Machine string `json:"machine"`
	// PublicKey is the release key to pin, in standard base64.
	PublicKey string `json:"public_key"`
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

// Handoff is what a newly started farm server tells the one already running.
type Handoff struct {
	HandshakeVersion int     `json:"handshake_version"`
	Pairing          Pairing `json:"pairing"`
	// Slots is a run slot count a server of an earlier build named.
	// A later build sends none and ignores one, since the policy sizes a server's pool.
	Slots int `json:"slots,omitempty"`
}

// HandoffAnswer is the running farm server's answer to a Handoff.
type HandoffAnswer struct {
	// Joined says the running server stored the pairing and serves it from now on.
	Joined bool `json:"joined"`
	// Draining says the running server speaks another handshake version than the handoff names:
	// it grants nothing new and exits once its active runs end.
	Draining bool `json:"draining"`
	// Refusal says why the running server took neither step, with the way forward.
	Refusal string `json:"refusal,omitempty"`
}
