package transport_test

import (
	"sync"
	"testing"
	"time"

	"vsgo/internal/transport"
)

// TestSSHStateClosedOnIntentionalClose: a live transport reports
// ConnConnected, and an intentional Close moves it to ConnClosed
// without firing the disconnect hook.
func TestSSHStateClosedOnIntentionalClose(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	var logs []string
	var mu sync.Mutex
	st := dialKeepAliveTestSSH(t, srv, &logs, &mu)

	if got := st.State(); got != transport.ConnConnected {
		t.Fatalf("State() = %v, want ConnConnected", got)
	}

	disconnected := make(chan error, 1)
	st.SetOnDisconnect(func(err error) { disconnected <- err })

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if got := st.State(); got != transport.ConnClosed {
		t.Fatalf("State() after Close = %v, want ConnClosed", got)
	}
	select {
	case err := <-disconnected:
		t.Fatalf("onDisconnect fired on intentional Close: %v", err)
	default:
	}
}

// TestSSHStateLostOnKeepAliveDeath: when the server kills the live
// connection, the next keepalive probe fails and State() reports
// ConnLost (the hook observing it already sees ConnLost); a later
// intentional Close moves it to the terminal ConnClosed.
func TestSSHStateLostOnKeepAliveDeath(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	var logs []string
	var mu sync.Mutex
	st := dialKeepAliveTestSSH(t, srv, &logs, &mu)
	defer st.Close()

	if got := st.State(); got != transport.ConnConnected {
		t.Fatalf("State() = %v, want ConnConnected", got)
	}

	disconnected := make(chan error, 1)
	st.SetOnDisconnect(func(err error) { disconnected <- err })

	select {
	case <-srv.hit:
	case <-time.After(5 * time.Second):
		t.Fatal("no keepalive before kill")
	}
	if !srv.killConn() {
		t.Fatal("no server connection to kill")
	}

	select {
	case <-disconnected:
	case <-time.After(6 * time.Second):
		t.Fatal("transport never reported disconnect")
	}
	// notifyDisconnect flips the state before invoking the hook, so
	// by the time the hook fired the state is already ConnLost.
	if got := st.State(); got != transport.ConnLost {
		t.Fatalf("State() after keepalive death = %v, want ConnLost", got)
	}
	if !st.Closed() {
		t.Fatal("transport not closed after keepalive death")
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if got := st.State(); got != transport.ConnClosed {
		t.Fatalf("State() after Close following loss = %v, want ConnClosed", got)
	}
}
