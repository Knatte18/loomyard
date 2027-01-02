// Package farmwire is the protocol between the farm server and the caller that sends it work.
// It imports the standard library only.
//
// # Roles
//
// The two ends of a connection are the farm and the caller, named by the role labels `farm` and `caller`.
// Each holds the same token, which never travels.
//
// # Proofs and keys
//
// Each end draws a random challenge of ChallengeBytes bytes.
// An end's proof is HMAC-SHA256 under the token over its own role label and then both challenges.
// The farm's challenge comes before the caller's.
// A proof reflected back to its sender is therefore a proof of the wrong role.
//
// A connection has one session key per direction.
// Each is HMAC-SHA256 under the token over a direction label and then both challenges, in the same order.
// The direction labels are `farm-to-caller` and `caller-to-farm`.
//
// # Handshake
//
// The handshake runs before any frame, as raw writes of fixed length.
// Each end writes its 32-byte challenge and reads the peer's.
// It then writes its 32-byte proof, reads the peer's and checks it against the peer's role.
// Each read is bounded by Timing.Silence.
// A proof that does not verify ends the connection before any frame.
//
// # Frames
//
// A frame on the wire is a 17-byte header, its body and a 32-byte MAC, with every number big-endian:
//
//	type (1) | run id (4) | sequence number (8) | body length (4) | body | MAC (32)
//
// The MAC is HMAC-SHA256 under the sending direction's session key.
// It covers, in order, the direction label, the sequence number, the run id, the type and the body.
// Each direction numbers its frames from 0.
// A frame that fails its MAC or does not carry the next number ends the connection.
// A body holds at most MaxFrameBytes;
// an end refuses to send more and ends a connection that announces more.
//
// An end that sent nothing for a heartbeat period sends an empty heartbeat frame, which the peer's Receive consumes.
// A Receive that gets no whole frame within the silence bound ends the connection.
//
// A Mux shares one connection between runs by the run id of their data, results chunk, written chunk and end frames.
// A run that asked for its JUnit results file gets it back in FrameResultsChunk frames ahead of its end frame.
// Such a run's request may carry a ResultsConfig, which the farm writes beside the JUnit file before the first command.
// A test runner that reads the JUnit file's path from a config file alone reads it.
// Each holds a ResultsChunk of at most MaxChunkBytes, in order from offset 0,
// and the last chunk is marked.
// The farm sends a file of at most MaxResultsFileBytes only.
// A run whose commands wrote files in its tree names them in its RunResult's Written.
// The farm sends those files back in FrameWrittenChunk frames ahead of the end frame, one file after another.
// Each holds a WrittenChunk of at most MaxChunkBytes of one file, in order from offset 0,
// and its last chunk is marked.
// The farm sends at most MaxWrittenBytes of them, so a named file the caller did not get whole is one the farm dropped.
// Every other frame is a control frame, which goes to one receiver whatever its run id.
//
// The handshake's byte layout and the frame layout never change in a later build.
//
// # Runs
//
// The caller picks a run id and asks for slots with a LeaseRequest, which the farm answers with a LeaseAnswer.
// A RunRequest then starts the run,
// and the caller may cancel it at any point.
// The lease outlives its run, so the farm holds its slots until the caller cancels it or the connection ends.
// After a run's end frame, a further RunRequest of the same run id starts a follow-up run in the same directory.
// A QueueReport tells the caller who holds and who waits for the farm's slots.
// Its slot count is the slots the caller's peer can take,
// and its refusal says why the farm takes no new lease of that peer.
// Its pool is the farm's whole slot count, which every peer's runs share.
// It names the run of any peer that has the farm to itself, or waits to.
// Every frame of a run carries its run id.
//
// A LeaseRequest names the language of the caller's runs and the dependencies its worktree names.
// On a listener's unix socket it also names the peer whose farm the run is for,
// and the request the farm gets names none.
// A grant names those the farm's dependency cache of that language lacks.
// The run's data then opens with a tar stream of their files,
// and the RunRequest names its length.
// Its paths lie below the language's dependency file root.
// The protocol does not fix how the files of each kind lie below that root.
// A LeaseRequest may also list data directories below the caller's home, with the path, size and digest of each file.
// A grant then says that the farm keeps such files, and names the digests of those it lacks.
// The RunRequest names the digests it sends, whose contents follow the dependency streams as they are, in that order.
// The farm lays each directory out below the home of every run of the lease.
// A farm of an earlier build drops the list unread, and its grant does not say it keeps the files.
// A grant also names the trees the farm's store of the caller's hub holds.
// A RunRequest that names a base tree, the tree of the caller's commit, sends a pack next, of the length it names.
// The pack holds the objects of that tree the store's trees do not reach,
// and the store keeps them.
// A tar stream of the files that differ from the base tree follows.
// The farm checks the base tree out, removes the paths the request names and unpacks those files over it.
// A RunRequest that names no base tree sends the tar stream of the whole tree there instead.
// A RunRequest that names a build key runs the caller's build as its first command.
// The farm keeps the tree as that build left it.
// A later run of the same key starts from that tree and skips the build,
// and its RunResult reports the reuse.
// A RunResult names a bounded number of the crash reports the run's crashed runtimes wrote.
// The run's output carries what the farm could read of them.
// A RunResult names the most memory each command held, by directory below the tree up to a bound on their bytes.
// A RunRequest may ask about one file of the tree, and the RunResult says when the tree lacks it after the commands.
// The messages travel as JSON,
// and a listener's unix socket wraps them in a SocketMessage.
// A change to their shape bumps ProtocolVersion, except a field an end may leave out or drop unread.
//
// # Provisioning
//
// The farm's Hello names the held toolchains a caller may count on, of every language it runs,
// and its git and tmux version lines.
// A held one the farm may soon remove is left out.
// Each is named by its version and the digest of its distribution's content, which DistributionDigest gives.
// It still names its Go versions alone too, a field of the frozen Hello.
// It names the OS packages it has of those its caller asked for before, its language's own included.
// It also names the machine's hardware thread count, by which the caller sizes the parallelism of a run's commands.
// A farm may be held to fewer CPUs while a connection stands, so each LeaseAnswer names the CPUs its runs may use.
// The caller takes that number ahead of the Hello's.
// A LeaseAnswer also names the memory the farm's runs may still take, by which the caller sizes its run.
// Each RunResult names the fewer of the CPUs the farm read before and after its run.
// After the Hello the caller sends a Provision naming its toolchain and the packages its runs need.
// When the Hello lacks that toolchain of that digest, the caller's distribution of it follows.
// It travels as a tar stream of FrameToolchainData frames.
// An empty FrameToolchainEnd frame ends the stream.
// A caller that cannot send the whole distribution closes the connection and sends no end frame,
// so an end frame always means a whole stream.
// A Provision may also name the caller's toolchains of other languages, which its runs use or need on PATH.
// The distributions of those the Hello lacks follow the first, in the Provision's order, each with its own end frame.
// A caller sends no Provision to a farm whose Hello names another protocol version.
// The farm answers with a ProvisionState once it holds what the Provision named, or once it failed to.
// A run request names the toolchain its builds and commands use, and the toolchains of other languages it also gets.
// The run's RunResult names those other toolchains again, as the run had them on PATH.
// A lease request's dependency of such a language names its language,
// and the run's data then carries a dependency stream per language that has missing ones, the run's own first.
// A RunRequest that sets MeasuresLoad has the RunResult say how busy other work kept the CPUs the farm's runs may use.
// The CPUs a run yielded to a landing count as busy too.
//
// # Update
//
// A farm changes its binary only by a release, which a caller pushes in place of a Provision.
// A farm that takes no run of the caller answers with a ProvisionState that is down.
// SwappedFlag starts a farm server that a server of another build put in place, so it is frozen with the handshake.
// A server of an earlier build passes SlotsFlag on that restart, so it is frozen with it;
// a later server ignores its count.
//
// # Release
//
// A farm takes releases from its caller.
// Its Hello names the key it pins and the machine that key came from, both empty while it holds no pin.
// It names the serials of the releases the farm runs, holds pending and refused,
// and a ReleaseRefusal gives the build and cause of each refused release above the running one.
// The caller sends a FrameReleaseHeld holding a ReleaseHeld once after the Hello.
// It names the caller's machine, the release key it trusts and the serial of the verified release it holds.
//
// A caller pushes a release with a FrameReleasePush holding a ReleasePush, which carries the signed manifest.
// The plugin tar follows in FrameReleasePushChunk frames, each a ReleaseChunk of part ReleasePartPlugin.
// The release's lym binary follows the tar in FrameUpdateChunk frames, each holding an UpdateChunk.
// Each of the two travels in order from offset 0,
// and its last chunk is marked.
// A push of a release whose lym is the build the Hello names sends no chunk of lym.
//
// A farm offers a signed release to its caller in a FrameReleaseOffer holding a ReleaseOffer.
// A caller that wants it sends a FrameReleaseFetch holding a ReleaseFetch, which names the offered serial.
// The farm answers with FrameReleaseChunk frames, each a ReleaseChunk of at most MaxChunkBytes of one part.
// The parts are ReleasePartLym and ReleasePartPlugin.
// Every part travels in order from offset 0,
// and its last chunk is marked.
// A part holds at most MaxReleasePartBytes,
// and a caller ends the fetch of a longer one.
// A caller may also fetch, unoffered, the release the Hello names as running.
// The farm then sends a FrameReleaseOffer of that release ahead of the chunks, so the caller gets its signed manifest.
// A farm of an earlier build sends the chunks alone, by which the caller knows it gets no signed manifest.
// The release frames carry no run id and are frozen.
// A farm of a later build therefore offers a release to any caller that knows them.
// An end that predates them drops them, so they bump no ProtocolVersion.
//
// # Peer exchange
//
// Two peer services hold no shared token;
// DialPeer and AcceptPeer open their connection instead of Handshake.
// Each of their messages travels in clear text as a fixed protocol label, a 4-byte length and a JSON body.
// The dialling end sends a PeerHello with its name, a fresh X25519 share and Asking.
// The answering end sends a PeerHello with its name, its share, its public key for that name and its release key.
// With Asking set the connection ends there.
// Otherwise three messages follow.
// The dialling end sends a PeerKey with the key it uses toward the peer.
// The answering end sends a PeerProof with the key it uses toward that one and its signature.
// The dialling end then sends a PeerProof with its signature.
// Each signature is Ed25519 over the label and the signer's side, followed by both names, both shares and both keys.
// Each of these is length-prefixed,
// and the dialling end's value comes first.
//
// Every later frame has the header of the frames above, with its body under AES-256-GCM in place of a MAC.
// The nonce is the frame's sequence number and the header is the additional data.
// The key of each direction is HKDF-SHA256 over the X25519 secret, salted with the SHA-256 of the signed text.
// A frame that does not open ends the connection.
//
// Each side then sends a FramePeerVerdict holding a PeerVerdict, whose empty Refusal admits the other.
// The caller then sends a FramePeerOffer holding a PeerOffer,
// and the farm answers with its own.
// The frames carry no run id,
// and a peer service ends a connection that sends anything else.
//
// After those each side sends a FramePeerLink holding a PeerLink,
// and the connection stays open as a link.
// On an open link each side sends fresh FramePeerOffer and FramePeerLink frames.
// A side that ends a link over a block sends one FramePeerVerdict that says so first.
// It also pushes a release with a FrameReleasePush, its FrameReleasePushChunk frames and its FrameUpdateChunk frames.
// Between sides whose PeerLink sets Mail, it also carries FramePeerMail letters and FramePeerMailAck answers.
// To a side whose PeerLink sets Farms, the other side also sends a FramePeerFarmRequest holding a PeerFarmRequest.
// To a side whose PeerLink sets Relayed, the other side also sends the frames of a relay.
// FramePeerIntroductions and FramePeerIntroductionKeys each hold PeerIntroductions.
// FramePeerRelayRequest holds a PeerRelay.
// A link ends on any other frame.
//
// A connection whose dialling side sets Farm in its verdict is a farm connection for one hub instead of a link.
// The answering side repeats that Farm in its verdict, or names a refusal.
// An answering side of an earlier build repeats nothing,
// and the dialling side then closes the connection.
// After the verdicts the connection carries FramePeerFarmData frames alone.
// Their bodies are the bytes of the token handshake and frames between a hub's listener and a farm server,
// so the token's proofs hold end to end while the network sees only encrypted frames.
//
// A connection whose dialling side sets Relay in its verdict joins a relay and one of the two ends it connects.
// The answering side repeats that Relay in its verdict, or names a refusal.
// After the verdicts the connection carries FramePeerRelayData frames alone.
// Their bodies are the bytes of a second connection of this protocol between the two ends.
//
// # Frozen messages
//
// The messages travel as JSON bodies whose field names are fixed.
// Hello is the farm's first frame after the proofs.
// UpdateChunk carries one piece of a pushed release's lym binary.
// ReleaseOffer carries a release's signed manifest,
// ReleaseFetch asks for its parts,
// and ReleaseChunk carries one piece.
// ReleaseHeld reports the release a caller holds,
// and ReleasePush opens a push of one.
// The server's modes are frozen too, among them refuse-release and its flag, as are the probe mode's exit codes:
// a server or a login script of one build runs a lym of another with them.
// The handshake and these messages never change their shape in a later build.
// Hello alone may gain fields at its end, which an earlier end ignores.
// It may also lose fields, whose names stay taken.
//
// # Pairing
//
// A Pairing is what a farm needs to serve one hub, the hub's token included.
// It travels in a PeerFarmRequest and on the farm server's unix socket, and DecodePairing is its one parser there.
// It names the HandshakeVersion of its sender, which is the version of the frozen part.
// Hello carries ProtocolVersion alone, so a protocol bump leaves every pairing decodable.
package farmwire
