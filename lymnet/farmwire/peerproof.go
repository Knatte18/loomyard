// peerproof.go holds the handshake of a connection between two peers.
// It proves the ed25519 key of each end and keys the encryption of every later frame.

package farmwire

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
)

// peerLabel names the protocol of the peer handshake.
// It opens every message of the handshake and every signed text.
const peerLabel = "lym-peer-link-1"

// maxPeerMessageBytes caps the body of a message of the handshake.
const maxPeerMessageBytes = 4 << 10

// peerShareBytes is the length of an X25519 private share.
const peerShareBytes = 32

// The two sides of a peer connection, as a signed text names its signer.
const (
	diallingSide  = "dialling"
	answeringSide = "answering"
)

// PeerKey is the public key the dialling side uses toward the answering side.
type PeerKey struct {
	PublicKey ed25519.PublicKey `json:"public_key"`
}

// PeerProof is one side's signature over the connection.
type PeerProof struct {
	// PublicKey is the key the answering side signs with;
	// the dialling side names none, having sent its own already.
	PublicKey ed25519.PublicKey `json:"public_key,omitempty"`
	Signature []byte            `json:"signature"`
}

// PeerVerdict is each side's first encrypted frame: whether it admits the other.
type PeerVerdict struct {
	// Refusal says why the sender does not admit the receiver, and is empty when it does.
	Refusal string `json:"refusal,omitempty"`
	// Farm makes the connection a farm connection for the hub it names, and is nil on a link.
	// An answering side that takes the farm connection repeats what the dialling side named.
	Farm *PeerFarm `json:"farm,omitempty"`
	// Relay makes the connection carry the relayed connection it names, and is nil on any other.
	// An answering side that takes it repeats what the dialling side named.
	Relay *PeerRelay `json:"relay,omitempty"`
}

// PeerHandshake is a connection between two peers after their hellos and before their proofs.
type PeerHandshake struct {
	// Theirs is the other end's hello.
	Theirs PeerHello

	conn     net.Conn
	timing   Timing
	dialling bool
	own      PeerHello
	secret   []byte
}

// DialPeer sends own as the dialling side of conn and reads the answering side's hello.
// It draws this end's share from random and sets it in the hello it sends.
// With own.Asking set the handshake ends here,
// and the result serves only to read Theirs.
// On any failure it closes conn.
// It returns ctx's error when ctx ends, and an error wrapping os.ErrDeadlineExceeded for a silent peer.
func DialPeer(ctx context.Context, conn net.Conn, own PeerHello, random io.Reader, timing Timing) (*PeerHandshake, error) {
	handshake := &PeerHandshake{conn: conn, timing: timing, dialling: true}
	share, err := newPeerShare(random)
	if err != nil {
		conn.Close()
		return nil, err
	}
	own.Share = share.PublicKey().Bytes()
	handshake.own = own
	if err := handshake.send(ctx, own); err != nil {
		return nil, err
	}
	if err := handshake.receive(ctx, &handshake.Theirs); err != nil {
		return nil, err
	}
	if own.Asking {
		return handshake, nil
	}
	if err := handshake.agree(share); err != nil {
		return nil, err
	}
	return handshake, nil
}

// AcceptPeer reads the dialling side's hello from conn and sends the hello answer returns for it.
// It draws this end's share from random and sets it in that hello.
// When the dialling side's hello is Asking the handshake ends here,
// and the result serves only to read Theirs.
// On any failure, an error of answer included, it closes conn.
// It returns ctx's error when ctx ends, and an error wrapping os.ErrDeadlineExceeded for a silent peer.
func AcceptPeer(ctx context.Context, conn net.Conn, answer func(theirs PeerHello) (PeerHello, error), random io.Reader, timing Timing) (*PeerHandshake, error) {
	handshake := &PeerHandshake{conn: conn, timing: timing}
	if err := handshake.receive(ctx, &handshake.Theirs); err != nil {
		return nil, err
	}
	own, err := answer(handshake.Theirs)
	if err != nil {
		conn.Close()
		return nil, err
	}
	share, err := newPeerShare(random)
	if err != nil {
		conn.Close()
		return nil, err
	}
	own.Share = share.PublicKey().Bytes()
	handshake.own = own
	if err := handshake.send(ctx, own); err != nil {
		return nil, err
	}
	if handshake.Theirs.Asking {
		return handshake, nil
	}
	if err := handshake.agree(share); err != nil {
		return nil, err
	}
	return handshake, nil
}

// Prove exchanges the two proofs and returns the encrypted connection and the key the other end proved.
// It calls identify once with the public key the other end claims, for the private key this end signs with.
// Each read and write is bounded by Timing.Silence.
// On any failure it closes the connection,
// and it returns ErrProof for a proof that does not verify.
// The returned connection sends heartbeats until it is closed.
func (h *PeerHandshake) Prove(identify func(claimed ed25519.PublicKey) (ed25519.PrivateKey, error)) (*Conn, ed25519.PublicKey, error) {
	prove := h.proveAnswering
	if h.dialling {
		prove = h.proveDialling
	}
	diallingKey, answeringKey, err := prove(identify)
	if err != nil {
		h.conn.Close()
		return nil, nil, err
	}
	proved := diallingKey
	if h.dialling {
		proved = answeringKey
	}
	return h.encrypted(h.signedText("", diallingKey, answeringKey)), proved, nil
}

// proveDialling runs the dialling side's proofs and returns the dialling and the answering side's keys.
func (h *PeerHandshake) proveDialling(identify func(ed25519.PublicKey) (ed25519.PrivateKey, error)) (own, theirs ed25519.PublicKey, err error) {
	private, err := identifyPeer(identify, h.Theirs.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	own = private.Public().(ed25519.PublicKey)
	if err := h.send(context.Background(), PeerKey{PublicKey: own}); err != nil {
		return nil, nil, err
	}
	var proof PeerProof
	if err := h.receive(context.Background(), &proof); err != nil {
		return nil, nil, err
	}
	if err := checkPeerKey(proof.PublicKey); err != nil {
		return nil, nil, err
	}
	if !ed25519.Verify(proof.PublicKey, h.signedText(answeringSide, own, proof.PublicKey), proof.Signature) {
		return nil, nil, ErrProof
	}
	signature := ed25519.Sign(private, h.signedText(diallingSide, own, proof.PublicKey))
	if err := h.send(context.Background(), PeerProof{Signature: signature}); err != nil {
		return nil, nil, err
	}
	return own, proof.PublicKey, nil
}

// proveAnswering runs the answering side's proofs and returns the dialling and the answering side's keys.
func (h *PeerHandshake) proveAnswering(identify func(ed25519.PublicKey) (ed25519.PrivateKey, error)) (theirs, own ed25519.PublicKey, err error) {
	var claimed PeerKey
	if err := h.receive(context.Background(), &claimed); err != nil {
		return nil, nil, err
	}
	private, err := identifyPeer(identify, claimed.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	own = private.Public().(ed25519.PublicKey)
	signature := ed25519.Sign(private, h.signedText(answeringSide, claimed.PublicKey, own))
	if err := h.send(context.Background(), PeerProof{PublicKey: own, Signature: signature}); err != nil {
		return nil, nil, err
	}
	var proof PeerProof
	if err := h.receive(context.Background(), &proof); err != nil {
		return nil, nil, err
	}
	if !ed25519.Verify(claimed.PublicKey, h.signedText(diallingSide, claimed.PublicKey, own), proof.Signature) {
		return nil, nil, ErrProof
	}
	return claimed.PublicKey, own, nil
}

// identifyPeer returns the private key identify gives for claimed, once claimed is a key's length.
func identifyPeer(identify func(ed25519.PublicKey) (ed25519.PrivateKey, error), claimed ed25519.PublicKey) (ed25519.PrivateKey, error) {
	if err := checkPeerKey(claimed); err != nil {
		return nil, err
	}
	return identify(claimed)
}

// checkPeerKey refuses a key the peer sent that has not the length of an ed25519 public key.
func checkPeerKey(key ed25519.PublicKey) error {
	if len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("farmwire: the peer sent a public key of %d bytes, not %d", len(key), ed25519.PublicKeySize)
	}
	return nil
}

// signedText returns the text the end on side signs: the label, side, and both ends' names, shares and keys.
// Each part is preceded by its length,
// and the dialling end's value comes before the answering end's.
func (h *PeerHandshake) signedText(side string, diallingKey, answeringKey ed25519.PublicKey) []byte {
	dialling, answering := h.Theirs, h.own
	if h.dialling {
		dialling, answering = h.own, h.Theirs
	}
	var text []byte
	for _, part := range [][]byte{
		[]byte(peerLabel), []byte(side), []byte(dialling.Machine), []byte(answering.Machine),
		dialling.Share, answering.Share, diallingKey, answeringKey,
	} {
		text = binary.BigEndian.AppendUint32(text, uint32(len(part)))
		text = append(text, part...)
	}
	return text
}

// agree sets the secret the two ends share, from this end's share and the other end's.
func (h *PeerHandshake) agree(share *ecdh.PrivateKey) error {
	theirs, err := ecdh.X25519().NewPublicKey(h.Theirs.Share)
	if err == nil {
		h.secret, err = share.ECDH(theirs)
	}
	if err != nil {
		h.conn.Close()
		return fmt.Errorf("farmwire: the peer's share is not usable: %w", err)
	}
	return nil
}

// encrypted returns the connection whose frames are sealed under keys derived from the secret and transcript.
func (h *PeerHandshake) encrypted(transcript []byte) *Conn {
	salt := sha256.Sum256(transcript)
	toAnswering := h.frameCipher(salt[:], diallingSide+"-to-"+answeringSide)
	toDialling := h.frameCipher(salt[:], answeringSide+"-to-"+diallingSide)
	c := &Conn{conn: h.conn, timing: h.timing, done: make(chan struct{}), sealer: toDialling, opener: toAnswering}
	if h.dialling {
		c.sealer, c.opener = toAnswering, toDialling
	}
	go c.heartbeats()
	return c
}

// frameCipher returns the AES-256-GCM cipher of the frames of one direction.
func (h *PeerHandshake) frameCipher(salt []byte, direction string) cipher.AEAD {
	// Every length here is fixed, so none of the three calls can fail.
	key, err := hkdf.Key(sha256.New, h.secret, salt, peerLabel+" "+direction, 32)
	if err != nil {
		panic(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return aead
}

// newPeerShare returns a fresh X25519 private share drawn from random.
func newPeerShare(random io.Reader) (*ecdh.PrivateKey, error) {
	seed := make([]byte, peerShareBytes)
	if _, err := io.ReadFull(random, seed); err != nil {
		return nil, fmt.Errorf("farmwire: read a share: %w", err)
	}
	return ecdh.X25519().NewPrivateKey(seed)
}

// send writes message as one message of the handshake: the label, the body's length and the JSON body.
func (h *PeerHandshake) send(ctx context.Context, message any) error {
	body, err := json.Marshal(message)
	if err != nil {
		h.conn.Close()
		return fmt.Errorf("farmwire: encode a handshake message: %w", err)
	}
	wire := binary.BigEndian.AppendUint32([]byte(peerLabel), uint32(len(body)))
	wire = append(wire, body...)
	return h.bounded(ctx, func() error {
		_, err := h.conn.Write(wire)
		return err
	})
}

// receive reads one message of the handshake into message.
func (h *PeerHandshake) receive(ctx context.Context, message any) error {
	return h.bounded(ctx, func() error {
		head := make([]byte, len(peerLabel)+4)
		if _, err := io.ReadFull(h.conn, head); err != nil {
			return err
		}
		if string(head[:len(peerLabel)]) != peerLabel {
			return fmt.Errorf("the peer does not speak the handshake %s", peerLabel)
		}
		length := binary.BigEndian.Uint32(head[len(peerLabel):])
		if length > maxPeerMessageBytes {
			return fmt.Errorf("the peer announced a handshake message of %d bytes, over the cap of %d bytes", length, maxPeerMessageBytes)
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(h.conn, body); err != nil {
			return err
		}
		return json.Unmarshal(body, message)
	})
}

// bounded runs one read or write of the connection within the silence bound and ctx.
// On any failure it closes the connection.
func (h *PeerHandshake) bounded(ctx context.Context, run func() error) error {
	finished := make(chan error, 1)
	go func() { finished <- run() }()
	select {
	case err := <-finished:
		if err != nil {
			h.conn.Close()
			return fmt.Errorf("farmwire: peer handshake: %w", err)
		}
		return nil
	case <-h.timing.After(h.timing.Silence):
		h.conn.Close()
		<-finished
		return fmt.Errorf("farmwire: the peer sent no handshake bytes within %s: %w", h.timing.Silence, os.ErrDeadlineExceeded)
	case <-ctx.Done():
		h.conn.Close()
		<-finished
		return ctx.Err()
	}
}
