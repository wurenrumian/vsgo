package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// fakeSigner is a canned ssh.Signer: Sign returns a fixed signature
// or error. It stands in for an agent signer whose hardware-key
// touch was declined (or whose agent died mid-auth): x/crypto/ssh
// would swallow that error per-method, so the wrapper must log it.
type fakeSigner struct {
	pub ssh.PublicKey
	sig *ssh.Signature
	err error
}

func (f fakeSigner) PublicKey() ssh.PublicKey { return f.pub }

func (f fakeSigner) Sign(rnd io.Reader, challenge []byte) (*ssh.Signature, error) {
	return f.sig, f.err
}

func (f fakeSigner) SignWithAlgorithm(rnd io.Reader, challenge []byte, algo string) (*ssh.Signature, error) {
	return f.sig, f.err
}

func newFakeSigners(t *testing.T) (ok, failing fakeSigner) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	ok = fakeSigner{pub: signer.PublicKey(), sig: &ssh.Signature{Format: signer.PublicKey().Type(), Blob: []byte("sig")}}
	failing = fakeSigner{
		pub: signer.PublicKey(),
		err: errors.New("agent: touch required: user declined"),
	}
	return ok, failing
}

// T-0021 T1 (fixture-reachable half): an agent signing failure is
// logged with the underlying error visible (contains "failed", so
// the app surfaces it as a toast) instead of vanishing silently;
// a successful sign logs nothing.
func TestAgentSignerFailureIsLogged(t *testing.T) {
	ok, failing := newFakeSigners(t)
	var logs []string
	logf := func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	wrapped := wrapAgentSigners([]ssh.Signer{failing, ok}, logf)
	if len(wrapped) != 2 {
		t.Fatalf("wrapped %d signers, want 2", len(wrapped))
	}

	if _, err := wrapped[0].Sign(rand.Reader, []byte("challenge")); err == nil {
		t.Fatal("failing signer Sign returned nil error")
	} else if !strings.Contains(err.Error(), "touch required") {
		t.Fatalf("Sign err = %v, want touch error preserved", err)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "agent signing failed") || !strings.Contains(joined, "touch required") {
		t.Fatalf("logs = %q, want visible agent signing failure", joined)
	}

	// AlgorithmSigner path (what x/crypto/ssh actually calls when
	// the signer supports it) must log too.
	logs = nil
	as, isAlgo := wrapped[0].(ssh.AlgorithmSigner)
	if !isAlgo {
		t.Fatal("wrapped signer does not implement AlgorithmSigner; RSA/agent algo negotiation would regress")
	}
	if _, err := as.SignWithAlgorithm(rand.Reader, []byte("challenge"), ""); err == nil {
		t.Fatal("failing SignWithAlgorithm returned nil error")
	}
	if joined := strings.Join(logs, "\n"); !strings.Contains(joined, "agent signing failed") {
		t.Fatalf("logs = %q, want failure logged on algorithm path", joined)
	}

	// Success path: signature passes through, nothing logged.
	logs = nil
	sig, err := wrapped[1].Sign(rand.Reader, []byte("challenge"))
	if err != nil {
		t.Fatalf("ok signer Sign: %v", err)
	}
	if sig == nil {
		t.Fatal("ok signer returned nil signature")
	}
	if len(logs) != 0 {
		t.Fatalf("logs = %q, want silent success", logs)
	}
}
