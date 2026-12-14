// messages.go declares the frame types and the frozen messages, whose JSON field names never change.

package farmwire

import "time"

// ProtocolVersion is the version of the protocol past its frozen part.
const ProtocolVersion = 14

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

// UpdateProbeBound bounds a probe of a new binary before it replaces an installed one.
const UpdateProbeBound = 2 * time.Minute

// The parts of a release, as a ReleaseChunk names them.
const (
	ReleasePartLym    = "lym"
	ReleasePartFarm   = "lymfarm"
	ReleasePartPlugin = "plugin"
)

// FrameType says what a frame's body holds.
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
)

// Hello is the farm's first message after the proofs: what it runs and what it offers.
// A later build may append fields, which an earlier end ignores; it never renames or drops one.
type Hello struct {
	// BuildID is the SHA-256 of the farm server's own binary, in hex.
	BuildID  string `json:"build_id"`
	Protocol int    `json:"protocol_version"`
	Slots    int    `json:"slots"`
	Machine  string `json:"machine"`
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

// ReleaseFetch asks for the parts of the offered release with the serial it names.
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

// Handoff is what a newly started farm server tells the one already running.
type Handoff struct {
	HandshakeVersion int     `json:"handshake_version"`
	Pairing          Pairing `json:"pairing"`
	// Slots is the run slot count the new server would offer; 0, as a server that predates the field sends, names none.
	Slots int `json:"slots,omitempty"`
}

// HandoffAnswer is the running farm server's answer to a Handoff.
type HandoffAnswer struct {
	// Joined says the running server stored the pairing and serves it from now on.
	Joined bool `json:"joined"`
	// Draining says the running server speaks another handshake version or offers fewer slots than the handoff names:
	// it grants nothing new and exits once its active runs end.
	Draining bool `json:"draining"`
	// Refusal says why the running server took neither step, with the way forward.
	Refusal string `json:"refusal,omitempty"`
}
