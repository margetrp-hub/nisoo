package relaye2e

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestHandshakeEncryptDecryptAndReplayWindow(t *testing.T) {
	code, err := GenerateConnectCode()
	if err != nil {
		t.Fatalf("GenerateConnectCode: %v", err)
	}
	if len(code) != 43 {
		t.Fatalf("expected 43-char base64url connectCode, got %d", len(code))
	}

	rt1, err := DeriveRoutingToken(code)
	if err != nil || len(rt1) == 0 || rt1 == code {
		t.Fatalf("unexpected routing token: %q err=%v", rt1, err)
	}

	initState, clientHi, err := StartInitiator("mob-1", "iPhone", "lan")
	if err != nil {
		t.Fatalf("StartInitiator: %v", err)
	}
	serverHi, expectedCI, serverCiph, err := ResponderHello(clientHi, code, "desk-1")
	if err != nil {
		t.Fatalf("ResponderHello: %v", err)
	}
	clientOk, clientCiph, err := initState.Finish(serverHi, code)
	if err != nil {
		t.Fatalf("Initiator.Finish: %v", err)
	}
	if err := VerifyConfirmI(expectedCI, clientOk.ConfirmI); err != nil {
		t.Fatalf("VerifyConfirmI: %v", err)
	}

	// Bidirectional encrypted frames
	msg0 := []byte(`{"t":"hreq","id":"r1","method":"GET","path":"/healthz"}`)
	pkt0, err := clientCiph.Seal(msg0)
	if err != nil {
		t.Fatalf("client Seal: %v", err)
	}
	got0, err := serverCiph.Open(pkt0)
	if err != nil || !bytes.Equal(got0, msg0) {
		t.Fatalf("server Open mismatch: got=%q err=%v", got0, err)
	}

	// Exact replay must fail with ErrReplayed
	if _, err := serverCiph.Open(pkt0); !errors.Is(err, ErrReplayed) {
		t.Fatalf("expected ErrReplayed on duplicate packet, got %v", err)
	}

	// Out-of-order within window (pkt2 then pkt1) must succeed
	pkt1, _ := clientCiph.Seal([]byte("one"))
	pkt2, _ := clientCiph.Seal([]byte("two"))
	if got, err := serverCiph.Open(pkt2); err != nil || string(got) != "two" {
		t.Fatalf("out-of-order pkt2 failed: %q %v", got, err)
	}
	if got, err := serverCiph.Open(pkt1); err != nil || string(got) != "one" {
		t.Fatalf("out-of-order pkt1 failed: %q %v", got, err)
	}

	// Stale packet outside 1024-packet window must be rejected
	stalePkt, _ := clientCiph.Seal([]byte("stale"))
	for i := 0; i < ReplayWindowSize+5; i++ {
		p, _ := clientCiph.Seal([]byte("advance"))
		if _, err := serverCiph.Open(p); err != nil {
			t.Fatalf("advance seq %d failed: %v", i, err)
		}
	}
	if _, err := serverCiph.Open(stalePkt); !errors.Is(err, ErrReplayed) {
		t.Fatalf("expected ErrReplayed for stale packet outside window, got %v", err)
	}

	// Server -> Client direction works cleanly
	reply := []byte(`{"t":"hres","id":"r1","status":200}`)
	spkt, err := serverCiph.Seal(reply)
	if err != nil {
		t.Fatalf("server Seal: %v", err)
	}
	gotReply, err := clientCiph.Open(spkt)
	if err != nil || !bytes.Equal(gotReply, reply) {
		t.Fatalf("client Open mismatch: %q %v", gotReply, err)
	}
}

func TestHandshakeRejectsWrongConnectCodeAndVerifiesPairingReplaced(t *testing.T) {
	codeA, _ := GenerateConnectCode()
	codeB, _ := GenerateConnectCode()
	initState, clientHi, _ := StartInitiator("mob-1", "Phone", "relay")
	serverHi, _, _, err := ResponderHello(clientHi, codeA, "desk-1")
	if err != nil {
		t.Fatalf("ResponderHello: %v", err)
	}
	if _, _, err := initState.Finish(serverHi, codeB); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on mismatched code, got %v", err)
	}

	nonceI, _ := base64.RawURLEncoding.DecodeString(clientHi.Nonce)
	proof := SignPairingReplaced(codeA, nonceI)
	if !VerifyPairingReplaced(codeA, nonceI, proof) {
		t.Fatalf("expected valid pairing-replaced proof")
	}
	if VerifyPairingReplaced(codeB, nonceI, proof) {
		t.Fatalf("expected pairing-replaced proof to fail for wrong code")
	}
}

func TestEncodeQRAndSVGDataURI(t *testing.T) {
	uri := "nisoo://connect?lan=http%3A%2F%2F192.168.1.20%3A8080&u=wss%3A%2F%2Frelay.example.com&k=0123456789abcdefghijklmnopqrstuvwxyzABCDEFG&e2e=1&v=1"
	m, err := EncodeQR(uri)
	if err != nil {
		t.Fatalf("EncodeQR: %v", err)
	}
	if m.Size != 17+4*m.Version {
		t.Fatalf("invalid matrix size %d for version %d", m.Size, m.Version)
	}
	// Verify top-left 7x7 finder outer ring + center 3x3
	if !m.Modules[0][0] || !m.Modules[3][3] || m.Modules[1][1] {
		t.Fatalf("invalid top-left finder pattern")
	}
	// Verify fixed dark module at (4*version + 9, 8)
	if !m.Modules[4*m.Version+9][8] {
		t.Fatalf("missing fixed dark module")
	}
	dataURI, err := RenderQRSVGDataURI(uri)
	if err != nil {
		t.Fatalf("RenderQRSVGDataURI: %v", err)
	}
	if !strings.HasPrefix(dataURI, "data:image/svg+xml;base64,") {
		t.Fatalf("unexpected QR data URI prefix: %s", dataURI[:40])
	}
}
