// Package relaye2e implements Nisoo's pure-Go zero-CGO end-to-end encrypted mobile relay protocol.
// Key exchange: Ephemeral ECDH P-256 + HKDF-SHA256 (salted with 256-bit pairing connectCode).
// Framing: AES-256-GCM with 12-byte monotonic counter nonces and a 1024-packet sliding replay window.
package relaye2e

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

const (
	ProtocolDomain     = "nisoo-relay-e2e/v1"
	RoutingSalt        = "nisoo-relay-e2e/v1/routing"
	PairingReplacedTag = "nisoo-pairing-replaced"
	ReplayWindowSize   = 1024
	nonceLen           = 12
	gcmTagLen          = 16
)

var (
	ErrInvalidKey       = errors.New("relaye2e: invalid peer key or handshake payload")
	ErrAuthFailed       = errors.New("relaye2e: confirmation tag mismatch")
	ErrPacketTooShort   = errors.New("relaye2e: encrypted frame too short")
	ErrReplayed         = errors.New("relaye2e: duplicate or stale packet counter")
	ErrDecryptFailed    = errors.New("relaye2e: AEAD decryption failed")
	ErrCounterExhausted = errors.New("relaye2e: packet counter exhausted")
)

// GenerateConnectCode produces a 256-bit random pairing secret (43 unpadded base64url chars).
func GenerateConnectCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// DeriveRoutingToken derives an unlinkable 16-byte routing token from the pairing connectCode.
// Relay servers only observe RoutingTokenHash(routingToken) and never learn connectCode.
func DeriveRoutingToken(connectCode string) (string, error) {
	if connectCode == "" {
		return "", ErrInvalidKey
	}
	raw, err := hkdf.Key(sha256.New, []byte(connectCode), []byte(RoutingSalt), "", 16)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// RoutingTokenHash returns the lowercase hex SHA-256 of a routing token for blind relay registration.
func RoutingTokenHash(routingToken string) string {
	sum := sha256.Sum256([]byte(routingToken))
	return hex.EncodeToString(sum[:])
}

// SignPairingReplaced creates an authenticated proof that the desktop rotated away from oldCode.
func SignPairingReplaced(oldCode string, clientNonce []byte) string {
	mac := hmac.New(sha256.New, []byte(oldCode))
	_, _ = mac.Write([]byte(PairingReplacedTag))
	_, _ = mac.Write(clientNonce)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyPairingReplaced checks a pairing-replaced proof in constant time.
func VerifyPairingReplaced(oldCode string, clientNonce []byte, proofB64 string) bool {
	expected := SignPairingReplaced(oldCode, clientNonce)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(proofB64)) == 1
}

// SessionKeys holds directional AES-256-GCM keys and mutual handshake confirmation tags.
type SessionKeys struct {
	C2S      []byte // phone -> desktop AES-256 key
	S2C      []byte // desktop -> phone AES-256 key
	ConfirmR []byte // desktop confirmation tag
	ConfirmI []byte // phone confirmation tag
}

// DeriveSessionKeys computes the canonical transcript hash and derives four 32-byte keys via HKDF-SHA256.
func DeriveSessionKeys(sharedSecret []byte, connectCode string, epkI, epkR, nonceI, nonceR []byte) (SessionKeys, error) {
	if len(sharedSecret) == 0 || connectCode == "" || len(epkI) == 0 || len(epkR) == 0 || len(nonceI) != 16 || len(nonceR) != 16 {
		return SessionKeys{}, ErrInvalidKey
	}
	h := sha256.New()
	_, _ = h.Write([]byte(ProtocolDomain))
	_, _ = h.Write(epkI)
	_, _ = h.Write(epkR)
	_, _ = h.Write(nonceI)
	_, _ = h.Write(nonceR)
	transcript := h.Sum(nil)

	derive := func(label string) ([]byte, error) {
		info := make([]byte, len(label)+len(transcript))
		copy(info, label)
		copy(info[len(label):], transcript)
		return hkdf.Key(sha256.New, sharedSecret, []byte(connectCode), string(info), 32)
	}
	c2s, err := derive("c2s|")
	if err != nil {
		return SessionKeys{}, err
	}
	s2c, err := derive("s2c|")
	if err != nil {
		return SessionKeys{}, err
	}
	cr, err := derive("confirm-r|")
	if err != nil {
		return SessionKeys{}, err
	}
	ci, err := derive("confirm-i|")
	if err != nil {
		return SessionKeys{}, err
	}
	return SessionKeys{C2S: c2s, S2C: s2c, ConfirmR: cr, ConfirmI: ci}, nil
}

// HandshakeHi is sent by the initiator (phone) and answered by the responder (desktop).
type HandshakeHi struct {
	Type      string `json:"t"`
	Version   int    `json:"v,omitempty"`
	EPK       string `json:"epk"`
	Nonce     string `json:"n"`
	ConfirmR  string `json:"cr,omitempty"`
	DeviceID  string `json:"dev,omitempty"`
	Name      string `json:"name,omitempty"`
	Route     string `json:"route,omitempty"`
	DesktopID string `json:"desktopId,omitempty"`
}

// HandshakeOk is sent by the initiator after verifying ConfirmR.
type HandshakeOk struct {
	Type     string `json:"t"`
	ConfirmI string `json:"ci"`
}

// HandshakeErr reports an authenticated rejection (e.g. pairing-replaced or device_revoked).
type HandshakeErr struct {
	Type    string `json:"t"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Proof   string `json:"proof,omitempty"`
}

// ResponderHello completes the desktop half of the P-256 ECDH handshake and returns
// the reply frame, expected ConfirmI, and directional AES-256-GCM Cipher.
func ResponderHello(clientHi HandshakeHi, connectCode, desktopID string) (HandshakeHi, []byte, *Cipher, error) {
	epkI, err := base64.RawURLEncoding.DecodeString(clientHi.EPK)
	if err != nil {
		return HandshakeHi{}, nil, nil, ErrInvalidKey
	}
	nonceI, err := base64.RawURLEncoding.DecodeString(clientHi.Nonce)
	if err != nil || len(nonceI) != 16 {
		return HandshakeHi{}, nil, nil, ErrInvalidKey
	}
	peerPub, err := ecdh.P256().NewPublicKey(epkI)
	if err != nil {
		return HandshakeHi{}, nil, nil, ErrInvalidKey
	}
	privR, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return HandshakeHi{}, nil, nil, err
	}
	shared, err := privR.ECDH(peerPub)
	if err != nil {
		return HandshakeHi{}, nil, nil, ErrInvalidKey
	}
	nonceR := make([]byte, 16)
	if _, err := rand.Read(nonceR); err != nil {
		return HandshakeHi{}, nil, nil, err
	}
	epkR := privR.PublicKey().Bytes()
	keys, err := DeriveSessionKeys(shared, connectCode, epkI, epkR, nonceI, nonceR)
	if err != nil {
		return HandshakeHi{}, nil, nil, err
	}
	// Desktop sends with S2C and receives with C2S.
	ciph, err := NewCipher(keys.S2C, keys.C2S)
	if err != nil {
		return HandshakeHi{}, nil, nil, err
	}
	reply := HandshakeHi{
		Type:      "hi",
		Version:   1,
		EPK:       base64.RawURLEncoding.EncodeToString(epkR),
		Nonce:     base64.RawURLEncoding.EncodeToString(nonceR),
		ConfirmR:  base64.RawURLEncoding.EncodeToString(keys.ConfirmR),
		DesktopID: desktopID,
	}
	return reply, keys.ConfirmI, ciph, nil
}

// VerifyConfirmI validates the client's final ok confirmation tag in constant time.
func VerifyConfirmI(expected []byte, gotB64 string) error {
	got, err := base64.RawURLEncoding.DecodeString(gotB64)
	if err != nil || len(got) != len(expected) {
		return ErrAuthFailed
	}
	if subtle.ConstantTimeCompare(expected, got) != 1 {
		return ErrAuthFailed
	}
	return nil
}

// InitiatorState tracks a client-side handshake (used by tests and Go clients).
type InitiatorState struct {
	priv   *ecdh.PrivateKey
	nonceI []byte
}

// StartInitiator generates an ephemeral P-256 keypair and 16-byte nonce for the client.
func StartInitiator(deviceID, deviceName, route string) (*InitiatorState, HandshakeHi, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, HandshakeHi{}, err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, HandshakeHi{}, err
	}
	return &InitiatorState{priv: priv, nonceI: nonce}, HandshakeHi{
		Type:     "hi",
		Version:  1,
		EPK:      base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Nonce:    base64.RawURLEncoding.EncodeToString(nonce),
		DeviceID: deviceID,
		Name:     deviceName,
		Route:    route,
	}, nil
}

// Finish verifies the responder's hi+cr and produces the ok+ci frame and AES-256-GCM Cipher.
func (s *InitiatorState) Finish(serverHi HandshakeHi, connectCode string) (HandshakeOk, *Cipher, error) {
	epkR, err := base64.RawURLEncoding.DecodeString(serverHi.EPK)
	if err != nil {
		return HandshakeOk{}, nil, ErrInvalidKey
	}
	nonceR, err := base64.RawURLEncoding.DecodeString(serverHi.Nonce)
	if err != nil || len(nonceR) != 16 {
		return HandshakeOk{}, nil, ErrInvalidKey
	}
	gotCR, err := base64.RawURLEncoding.DecodeString(serverHi.ConfirmR)
	if err != nil {
		return HandshakeOk{}, nil, ErrAuthFailed
	}
	peerPub, err := ecdh.P256().NewPublicKey(epkR)
	if err != nil {
		return HandshakeOk{}, nil, ErrInvalidKey
	}
	shared, err := s.priv.ECDH(peerPub)
	if err != nil {
		return HandshakeOk{}, nil, ErrInvalidKey
	}
	keys, err := DeriveSessionKeys(shared, connectCode, s.priv.PublicKey().Bytes(), epkR, s.nonceI, nonceR)
	if err != nil {
		return HandshakeOk{}, nil, err
	}
	if subtle.ConstantTimeCompare(keys.ConfirmR, gotCR) != 1 {
		return HandshakeOk{}, nil, ErrAuthFailed
	}
	// Phone sends with C2S and receives with S2C.
	ciph, err := NewCipher(keys.C2S, keys.S2C)
	if err != nil {
		return HandshakeOk{}, nil, err
	}
	return HandshakeOk{
		Type:     "ok",
		ConfirmI: base64.RawURLEncoding.EncodeToString(keys.ConfirmI),
	}, ciph, nil
}

// replayWindow implements a 1024-packet sliding bitmask (16 x uint64).
type replayWindow struct {
	initialized bool
	maxSeq      uint64
	bits        [ReplayWindowSize / 64]uint64
}

func (w *replayWindow) checkAndMark(seq uint64) bool {
	if !w.initialized {
		w.initialized = true
		w.maxSeq = seq
		w.bits[0] = 1
		return true
	}
	if seq > w.maxSeq {
		shift := seq - w.maxSeq
		if shift >= ReplayWindowSize {
			for i := range w.bits {
				w.bits[i] = 0
			}
		} else {
			w.shiftLeft(shift)
		}
		w.maxSeq = seq
		w.bits[0] |= 1
		return true
	}
	delta := w.maxSeq - seq
	if delta >= ReplayWindowSize {
		return false
	}
	word := delta / 64
	bit := delta % 64
	if (w.bits[word] & (uint64(1) << bit)) != 0 {
		return false
	}
	w.bits[word] |= uint64(1) << bit
	return true
}

func (w *replayWindow) shiftLeft(shift uint64) {
	wordShift := int(shift / 64)
	bitShift := shift % 64
	n := len(w.bits)
	for i := n - 1; i >= 0; i-- {
		var val uint64
		src := i - wordShift
		if src >= 0 {
			val = w.bits[src] << bitShift
			if bitShift > 0 && src-1 >= 0 {
				val |= w.bits[src-1] >> (64 - bitShift)
			}
		}
		w.bits[i] = val
	}
}

// Cipher provides thread-safe AES-256-GCM sealing and replay-protected opening.
type Cipher struct {
	sendMu  sync.Mutex
	sendAEAD cipher.AEAD
	sendSeq uint64

	recvMu   sync.Mutex
	recvAEAD cipher.AEAD
	window   replayWindow
}

// NewCipher builds a bidirectional AES-256-GCM session cipher.
func NewCipher(sendKey, recvKey []byte) (*Cipher, error) {
	if len(sendKey) != 32 || len(recvKey) != 32 {
		return nil, fmt.Errorf("%w: expected 32-byte keys", ErrInvalidKey)
	}
	sb, err := aes.NewCipher(sendKey)
	if err != nil {
		return nil, err
	}
	sa, err := cipher.NewGCM(sb)
	if err != nil {
		return nil, err
	}
	rb, err := aes.NewCipher(recvKey)
	if err != nil {
		return nil, err
	}
	ra, err := cipher.NewGCM(rb)
	if err != nil {
		return nil, err
	}
	return &Cipher{sendAEAD: sa, recvAEAD: ra}, nil
}

// Seal encrypts plaintext into `nonce(12) || ciphertext || tag(16)` with a monotonic counter.
func (c *Cipher) Seal(plaintext []byte) ([]byte, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.sendSeq == ^uint64(0) {
		return nil, ErrCounterExhausted
	}
	seq := c.sendSeq
	c.sendSeq++

	var nonce [nonceLen]byte
	binary.BigEndian.PutUint64(nonce[4:], seq)
	out := make([]byte, nonceLen, nonceLen+len(plaintext)+gcmTagLen)
	copy(out, nonce[:])
	out = c.sendAEAD.Seal(out, nonce[:], plaintext, nil)
	return out, nil
}

// Open authenticates, decrypts, and enforces the 1024-packet sliding replay window.
// Replay state is updated ONLY after AEAD authentication succeeds.
func (c *Cipher) Open(packet []byte) ([]byte, error) {
	if len(packet) < nonceLen+gcmTagLen {
		return nil, ErrPacketTooShort
	}
	nonce := packet[:nonceLen]
	if nonce[0] != 0 || nonce[1] != 0 || nonce[2] != 0 || nonce[3] != 0 {
		return nil, ErrDecryptFailed
	}
	seq := binary.BigEndian.Uint64(nonce[4:12])
	ct := packet[nonceLen:]

	c.recvMu.Lock()
	defer c.recvMu.Unlock()
	// Check authenticity BEFORE mutating replay window so forged packets cannot poison state.
	pt, err := c.recvAEAD.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	if !c.window.checkAndMark(seq) {
		return nil, ErrReplayed
	}
	return pt, nil
}
