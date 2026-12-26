package pulse

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/version"
)

// fakePulsePeer scripts the server side of a PulseAudio native connection on a
// private TCP or Unix socket so dial and cancellation tests need no real audio
// daemon or network blackhole (SVC-04, CFG-10, ADR 0003, #338).
//
// All fakePulsePeer methods return errors instead of calling t.Fatalf so they
// are safe to call from helper goroutines.
type fakePulsePeer struct {
	conn net.Conn
}

func listenFakePulse(t *testing.T, transport string) (net.Listener, string) {
	t.Helper()
	// Isolate fake-peer tests from the developer's real ~/.config/pulse/cookie
	// or PULSE_COOKIE environment variable (SVC-04, #338).
	t.Setenv("PULSE_COOKIE", "")
	switch transport {
	case "tcp":
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return ln, "tcp:" + ln.Addr().String()
	case "unix":
		// t.TempDir includes the full test name, which can exceed the kernel
		// AF_UNIX socket path limit.
		dir, err := os.MkdirTemp("", "apptrol-pulse-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		path := filepath.Join(dir, "native")
		ln, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return ln, "unix:" + path
	default:
		t.Fatalf("unknown transport %q", transport)
		return nil, ""
	}
}

func acceptFakePulse(ln net.Listener) (*fakePulsePeer, error) {
	type deadlineSetter interface{ SetDeadline(time.Time) error }
	if ds, ok := ln.(deadlineSetter); ok {
		if err := ds.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return nil, fmt.Errorf("set listener deadline: %w", err)
		}
	}
	c, err := ln.Accept()
	if err != nil {
		return nil, fmt.Errorf("accept: %w", err)
	}
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("set conn deadline: %w", err)
	}
	return &fakePulsePeer{conn: c}, nil
}

func mustAcceptFakePulse(t *testing.T, ln net.Listener) *fakePulsePeer {
	t.Helper()
	peer, err := acceptFakePulse(ln)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.close() })
	return peer
}

func (p *fakePulsePeer) close() error {
	return p.conn.Close()
}

// readRequest reads one PulseAudio control frame and returns its opcode,
// sequence tag, and remaining tagstruct payload.
func (p *fakePulsePeer) readRequest() (op uint32, seq uint32, rest []byte, err error) {
	var hdr [20]byte
	if _, err := io.ReadFull(p.conn, hdr[:]); err != nil {
		return 0, 0, nil, fmt.Errorf("read pulse frame header: %w", err)
	}
	length := binary.BigEndian.Uint32(hdr[0:4])
	payload := make([]byte, length)
	if _, err := io.ReadFull(p.conn, payload); err != nil {
		return 0, 0, nil, fmt.Errorf("read pulse frame payload: %w", err)
	}
	if len(payload) < 10 || payload[0] != 'L' || payload[5] != 'L' {
		return 0, 0, nil, fmt.Errorf("malformed pulse request payload: %x", payload)
	}
	return binary.BigEndian.Uint32(payload[1:5]), binary.BigEndian.Uint32(payload[6:10]), payload[10:], nil
}

func (p *fakePulsePeer) readAuth() (seq uint32, ver uint32, cookie []byte, err error) {
	op, seq, rest, err := p.readRequest()
	if err != nil {
		return 0, 0, nil, err
	}
	if op != proto.OpAuth {
		return 0, 0, nil, fmt.Errorf("opcode = %d, want OpAuth (%d)", op, proto.OpAuth)
	}
	if len(rest) < 10 || rest[0] != 'L' || rest[5] != 'x' {
		return 0, 0, nil, fmt.Errorf("malformed Auth payload: %x", rest)
	}
	ver = binary.BigEndian.Uint32(rest[1:5])
	n := binary.BigEndian.Uint32(rest[6:10])
	if uint32(len(rest[10:])) < n {
		return 0, 0, nil, fmt.Errorf("truncated Auth cookie: got %d, want %d", len(rest[10:]), n)
	}
	return seq, ver, rest[10 : 10+n], nil
}

func (p *fakePulsePeer) readSetClientName() (seq uint32, props map[string]string, err error) {
	op, seq, rest, err := p.readRequest()
	if err != nil {
		return 0, nil, err
	}
	if op != proto.OpSetClientName {
		return 0, nil, fmt.Errorf("opcode = %d, want OpSetClientName (%d)", op, proto.OpSetClientName)
	}
	props, err = parsePropListPayload(rest)
	if err != nil {
		return 0, nil, err
	}
	return seq, props, nil
}

// parsePropListPayload decodes a PulseAudio tagstruct PropList wire payload.
func parsePropListPayload(b []byte) (map[string]string, error) {
	if len(b) == 0 || b[0] != 'P' {
		return nil, fmt.Errorf("expected PropList tag 'P', got %x", b)
	}
	b = b[1:]
	props := make(map[string]string)
	for {
		if len(b) == 0 {
			return nil, errors.New("unterminated PropList")
		}
		if b[0] == 'N' {
			return props, nil
		}
		if b[0] != 't' {
			return nil, fmt.Errorf("expected key string tag 't', got %q", b[0])
		}
		b = b[1:]
		nul := bytes.IndexByte(b, 0)
		if nul < 0 {
			return nil, errors.New("unterminated PropList key")
		}
		key := string(b[:nul])
		b = b[nul+1:]
		if len(b) < 10 || b[0] != 'L' || b[5] != 'x' {
			return nil, fmt.Errorf("malformed PropList value header for %q: %x", key, b)
		}
		valLen := binary.BigEndian.Uint32(b[1:5])
		arbLen := binary.BigEndian.Uint32(b[6:10])
		if valLen != arbLen || uint32(len(b[10:])) < arbLen {
			return nil, fmt.Errorf("malformed PropList value length for %q: %d/%d", key, valLen, arbLen)
		}
		rawVal := b[10 : 10+arbLen]
		b = b[10+arbLen:]
		// proto.PropListString appends a trailing NUL byte.
		props[key] = strings.TrimSuffix(string(rawVal), "\x00")
	}
}

func (p *fakePulsePeer) replyUint32(seq, val uint32) error {
	body := make([]byte, 0, 5)
	body = append(body, 'L')
	body = binary.BigEndian.AppendUint32(body, val)
	return p.writeReply(seq, body)
}

func (p *fakePulsePeer) replyAuth(seq, ver uint32) error {
	return p.replyUint32(seq, ver)
}

func (p *fakePulsePeer) replySetClientName(seq uint32) error {
	return p.replyUint32(seq, 1)
}

func (p *fakePulsePeer) replyEmpty(seq uint32) error {
	return p.writeReply(seq, nil)
}

func (p *fakePulsePeer) writeReply(seq uint32, body []byte) error {
	return p.writeResponse(proto.OpReply, seq, body)
}

func (p *fakePulsePeer) writeResponse(op, seq uint32, body []byte) error {
	payload := make([]byte, 0, 10+len(body))
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, op)
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, seq)
	payload = append(payload, body...)
	var hdr [20]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(hdr[4:8], 0xffffffff)
	if _, err := p.conn.Write(hdr[:]); err != nil {
		return fmt.Errorf("write pulse header: %w", err)
	}
	if _, err := p.conn.Write(payload); err != nil {
		return fmt.Errorf("write pulse payload: %w", err)
	}
	return nil
}

func (p *fakePulsePeer) expectClosed() error {
	if err := p.conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	var b [1]byte
	if _, err := p.conn.Read(b[:]); !errors.Is(err, io.EOF) {
		return fmt.Errorf("peer read after close = %w, want io.EOF (client must close socket)", err)
	}
	return nil
}

func (p *fakePulsePeer) requireClosed(t *testing.T) {
	t.Helper()
	if err := p.expectClosed(); err != nil {
		t.Error(err)
	}
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

// Canceling ctx during Auth or SetClientName must return promptly with
// context.Canceled and close the underlying TCP or Unix socket so the dial
// never keeps running in the background (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_DialCancelsDuringHandshake(t *testing.T) {
	for _, transport := range []string{"tcp", "unix"} {
		for _, phase := range []string{"Auth", "SetClientName"} {
			t.Run(transport+"/"+phase, func(t *testing.T) {
				ln, server := listenFakePulse(t, transport)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				type dialResult struct {
					k   *conn
					err error
				}
				res := make(chan dialResult, 1)
				go func() {
					k, err := dial(ctx, server)
					res <- dialResult{k, err}
				}()

				peer := mustAcceptFakePulse(t, ln)
				seq, _, _, err := peer.readAuth()
				if err != nil {
					t.Fatal(err)
				}
				if phase == "SetClientName" {
					if err := peer.replyAuth(seq, 35); err != nil {
						t.Fatal(err)
					}
					op, _, _, err := peer.readRequest()
					if err != nil {
						t.Fatal(err)
					}
					if op != proto.OpSetClientName {
						t.Fatalf("opcode = %d, want OpSetClientName (%d)", op, proto.OpSetClientName)
					}
				}

				cancel()

				// Must return well before requestTimeout (2 s) and dialTimeout (5 s).
				select {
				case got := <-res:
					if got.k != nil {
						got.k.shutdown()
						t.Fatal("dial returned a connection after cancellation")
					}
					if !errors.Is(got.err, context.Canceled) {
						t.Errorf("dial err = %v, want context.Canceled", got.err)
					}
				case <-time.After(time.Second):
					t.Fatal("dial did not return promptly after context cancellation")
				}
				peer.requireClosed(t)
			})
		}
	}
}

// Even when the caller passes context.Background() with no deadline, dial
// bounds the socket open and handshake and closes the socket when the deadline
// expires (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_DialDeadlineExpiresDuringHandshake(t *testing.T) {
	for _, transport := range []string{"tcp", "unix"} {
		t.Run(transport, func(t *testing.T) {
			ln, server := listenFakePulse(t, transport)

			type dialResult struct {
				k   *conn
				err error
			}
			res := make(chan dialResult, 1)
			go func() {
				k, err := dialWith(context.Background(), server, 250*time.Millisecond, nil)
				res <- dialResult{k, err}
			}()

			peer := mustAcceptFakePulse(t, ln)
			// Under heavy -race load the deadline may expire before Auth arrives;
			// EOF means the client already closed the socket as required.
			if _, _, _, err := peer.readAuth(); err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}

			select {
			case got := <-res:
				if got.k != nil {
					got.k.shutdown()
					t.Fatal("dial returned a connection after deadline expired")
				}
				if !errors.Is(got.err, context.DeadlineExceeded) {
					t.Errorf("dial err = %v, want context.DeadlineExceeded", got.err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("dial did not return promptly when deadline expired")
			}
			peer.requireClosed(t)
		})
	}
}

// A dialer that ignores ctx and returns a connection after the deadline must
// have its late connection closed and dial must return an error (SVC-04,
// ADR 0003, ADR 0055, #338).
func TestSVC04_DialClosesLateSuccessConnection(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	t.Cleanup(func() {
		_ = clientSide.Close()
		_ = serverSide.Close()
	})
	if err := serverSide.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}

	k, err := dialWith(context.Background(), "tcp:192.0.2.1:4713", 30*time.Millisecond,
		func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			// Ignore ctx and return a live connection after the deadline.
			return clientSide, nil
		})
	if k != nil {
		k.shutdown()
		t.Fatal("dial returned a connection after late dial success")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dial err = %v, want context.DeadlineExceeded", err)
	}
	var b [1]byte
	if _, err := serverSide.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Errorf("late connection server read = %v, want io.EOF (must be closed)", err)
	}
}

// delayClearConn delays clearing the setup deadline so it runs after the
// deadline has passed, reproducing the deadline race at the end of dialEndpoint.
type delayClearConn struct {
	net.Conn
	deadline time.Time
	cleared  atomic.Bool
}

func (c *delayClearConn) SetDeadline(t time.Time) error {
	if !t.IsZero() {
		c.deadline = t
		return c.Conn.SetDeadline(t)
	}
	c.cleared.Store(true)
	if wait := time.Until(c.deadline); wait > 0 {
		time.Sleep(wait + 10*time.Millisecond)
	}
	return c.Conn.SetDeadline(t)
}

// If the setup deadline passes before nc.SetDeadline(time.Time{}) finishes,
// dial must close the connection and return DeadlineExceeded rather than
// returning a dead connection whose readLoop already exited (SVC-04, #338).
func TestSVC04_DialFailsWhenDeadlinePassesBeforeClear(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	peerErr := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerErr <- err
			return
		}
		defer func() { _ = peer.close() }()
		seq, _, _, err := peer.readAuth()
		if err != nil {
			peerErr <- err
			return
		}
		if err := peer.replyAuth(seq, 35); err != nil {
			peerErr <- err
			return
		}
		seq, _, err = peer.readSetClientName()
		if err != nil {
			peerErr <- err
			return
		}
		if err := peer.replySetClientName(seq); err != nil {
			peerErr <- err
			return
		}
		peerErr <- peer.expectClosed()
	}()

	var wrapped *delayClearConn
	k, err := dialWith(context.Background(), server, 500*time.Millisecond,
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			nc, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			wrapped = &delayClearConn{Conn: nc}
			return wrapped, nil
		})
	if k != nil {
		k.shutdown()
		t.Fatal("dial returned a connection after deadline passed during setup")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("dial err = %v, want context.DeadlineExceeded", err)
	}
	if wrapped == nil || !wrapped.cleared.Load() {
		t.Error("handshake did not reach SetDeadline(time.Time{}) before the setup budget expired")
	}
	if err := <-peerErr; err != nil {
		t.Errorf("peer: %v", err)
	}
}

// injectReadTimeoutOnClearConn forces a real os.ErrDeadlineExceeded in
// proto.Client's readLoop right before clearing the deadline, while dialCtx
// still has plenty of time left. proto.Client only emits ConnectionClosed on
// io.EOF, so this tests that readTrackingRW catches a dead readLoop.
type injectReadTimeoutOnClearConn struct {
	net.Conn
	sawReadErr chan struct{}
	once       atomic.Bool
}

func (c *injectReadTimeoutOnClearConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil && c.once.CompareAndSwap(false, true) {
		close(c.sawReadErr)
	}
	return n, err
}

func (c *injectReadTimeoutOnClearConn) SetDeadline(t time.Time) error {
	if !t.IsZero() {
		return c.Conn.SetDeadline(t)
	}
	if err := c.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		return err
	}
	<-c.sawReadErr
	// Allow readTrackingRW.Read to store the error and readLoop to exit.
	time.Sleep(5 * time.Millisecond)
	return c.Conn.SetDeadline(time.Time{})
}

// If proto.Client's readLoop records a non-EOF read error before setup
// finishes, dial must close the socket and return an error rather than
// returning a dead connection (SVC-04, ADR 0003, #338).
func TestSVC04_DialFailsWhenReadLoopRecordsError(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	peerErr := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerErr <- err
			return
		}
		defer func() { _ = peer.close() }()
		seq, _, _, err := peer.readAuth()
		if err != nil {
			peerErr <- err
			return
		}
		if err := peer.replyAuth(seq, 35); err != nil {
			peerErr <- err
			return
		}
		seq, _, err = peer.readSetClientName()
		if err != nil {
			peerErr <- err
			return
		}
		if err := peer.replySetClientName(seq); err != nil {
			peerErr <- err
			return
		}
		peerErr <- peer.expectClosed()
	}()

	k, err := dialWith(context.Background(), server, 5*time.Second,
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			nc, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &injectReadTimeoutOnClearConn{Conn: nc, sawReadErr: make(chan struct{})}, nil
		})
	if k != nil {
		k.shutdown()
		t.Fatal("dial returned a dead connection after readLoop failed")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("dial err = %v, want context.DeadlineExceeded", err)
	}
	if err := <-peerErr; err != nil {
		t.Errorf("peer: %v", err)
	}
}

// Canceling ctx mid-dial stops the socket open immediately and does not move
// on to later fallback entries in the server string (SVC-04, ADR 0003, #338).
func TestSVC04_DialCancelsMidDialWithoutTryingFallbacks(t *testing.T) {
	started := make(chan struct{})
	var attempts atomic.Int32

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := dialWith(ctx, "tcp:192.0.2.1:4713 tcp:192.0.2.2:4713", dialTimeout,
			func(ctx context.Context, _, _ string) (net.Conn, error) {
				if attempts.Add(1) == 1 {
					close(started)
				}
				<-ctx.Done()
				return nil, ctx.Err()
			})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("dial did not start")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("dial err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("dial did not return promptly after mid-dial cancellation")
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("dial attempts = %d, want 1 (must not try fallbacks after cancellation)", got)
	}
}

// Pre-canceled ctx fails immediately without opening a connection on either
// TCP or Unix sockets (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_DialHonorsAlreadyCanceledContext(t *testing.T) {
	for _, transport := range []string{"tcp", "unix"} {
		t.Run(transport, func(t *testing.T) {
			_, server := listenFakePulse(t, transport)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			k, err := dial(ctx, server)
			if k != nil {
				k.shutdown()
				t.Fatal("dial returned a connection for canceled ctx")
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("dial err = %v, want context.Canceled", err)
			}
		})
	}
}

// Dial falls back across server entries, authenticates with the configured
// cookie, negotiates protocol version, and leaves the live connection open
// after dial's internal setup context ends (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_DialFallbackAuthAndOutlivesSetupContext(t *testing.T) {
	wantCookie := []byte("example-pulse-cookie-bytes-01234")
	cookieFile := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(cookieFile, wantCookie, 0o600); err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	for _, transport := range []string{"tcp", "unix"} {
		t.Run(transport, func(t *testing.T) {
			ln, goodServer := listenFakePulse(t, transport)
			t.Setenv("PULSE_COOKIE", cookieFile)
			badUnix := "unix:" + filepath.Join(t.TempDir(), "missing.sock")
			serverList := "{other.example.com}unix:/nonexistent " + badUnix + " {" + host + "}" + goodServer

			peerErr := make(chan error, 1)
			go func() {
				peer, err := acceptFakePulse(ln)
				if err != nil {
					peerErr <- err
					return
				}
				defer func() { _ = peer.close() }()

				seq, ver, cookie, err := peer.readAuth()
				if err != nil {
					peerErr <- err
					return
				}
				if ver != 32 {
					peerErr <- fmt.Errorf("Auth version = %d, want 32", ver)
					return
				}
				if !bytes.Equal(cookie, wantCookie) {
					peerErr <- fmt.Errorf("Auth cookie = %q, want %q", cookie, wantCookie)
					return
				}
				// Reply with an older version to confirm version negotiation.
				if err := peer.replyAuth(seq, 28); err != nil {
					peerErr <- err
					return
				}

				seq, _, err = peer.readSetClientName()
				if err != nil {
					peerErr <- err
					return
				}
				if err := peer.replySetClientName(seq); err != nil {
					peerErr <- err
					return
				}

				// Answer one post-dial request to prove the setup deadline and
				// cancellation hook were cleared before dial returned.
				op, seq, _, err := peer.readRequest()
				if err != nil {
					peerErr <- err
					return
				}
				if op != proto.OpSubscribe {
					peerErr <- fmt.Errorf("post-dial opcode = %d, want OpSubscribe (%d)", op, proto.OpSubscribe)
					return
				}
				peerErr <- peer.replyEmpty(seq)
			}()

			k, err := dial(t.Context(), serverList)
			if err != nil {
				t.Fatalf("dial failed: %v", err)
			}
			defer k.shutdown()

			if got := k.c.Version().Version(); got != 28 {
				t.Errorf("negotiated version = %d, want 28", got)
			}
			if err := k.subscribe(); err != nil {
				t.Errorf("post-dial subscribe failed: %v", err)
			}
			if err := <-peerErr; err != nil {
				t.Errorf("peer: %v", err)
			}
		})
	}
}

// Client properties sent in SetClientName match Apptrol's existing six keys
// with no extra machine, host, user or language keys (SVC-04, CFG-10,
// ADR 0003, ADR 0055, #338).
func TestSVC04_DialClientPropertiesParity(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")

	type propResult struct {
		props map[string]string
		err   error
	}
	gotProps := make(chan propResult, 1)
	keepOpen := make(chan struct{})
	defer close(keepOpen)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			gotProps <- propResult{err: err}
			return
		}
		defer func() { _ = peer.close() }()

		seq, _, _, err := peer.readAuth()
		if err != nil {
			gotProps <- propResult{err: err}
			return
		}
		if err := peer.replyAuth(seq, 35); err != nil {
			gotProps <- propResult{err: err}
			return
		}
		seq, props, err := peer.readSetClientName()
		if err != nil {
			gotProps <- propResult{err: err}
			return
		}
		if err := peer.replySetClientName(seq); err != nil {
			gotProps <- propResult{err: err}
			return
		}
		gotProps <- propResult{props: props}
		<-keepOpen
	}()

	k, err := dial(t.Context(), server)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer k.shutdown()

	res := <-gotProps
	if res.err != nil {
		t.Fatalf("peer: %v", res.err)
	}
	ver, _, _ := version.Info()
	want := map[string]string{
		"application.name":           "Apptrol",
		"application.id":             "io.github.dzobash.apptrol",
		"application.version":        ver,
		"application.icon_name":      "apptrol",
		"application.process.id":     fmt.Sprint(os.Getpid()),
		"application.process.binary": "apptrol",
	}
	if !reflect.DeepEqual(res.props, want) {
		t.Errorf("SetClientName props = %v, want %v", res.props, want)
	}
}

// An unclosed '{' on its own returns a clean error instead of panicking as
// upstream v0.1.3 does (SVC-04, CFG-10, ADR 0055, #338).
func TestSVC04_DialUnclosedBraceReturnsError(t *testing.T) {
	for _, server := range []string{"{unclosed", "{"} {
		t.Run(server, func(t *testing.T) {
			k, err := dial(t.Context(), server)
			if k != nil {
				k.shutdown()
				t.Fatalf("dial(%q) returned a connection", server)
			}
			if err == nil {
				t.Fatalf("dial(%q) = nil error, want clean error", server)
			}
		})
	}
}

// Backend.Run cancels an in-flight stalled dial promptly when its context is
// canceled, closes the socket, and does not log a spurious audio_unreachable
// error on shutdown (SVC-04, ADR 0003, #338).
func TestSVC04_RunCancelsStalledDial(t *testing.T) {
	for _, transport := range []string{"tcp", "unix"} {
		t.Run(transport, func(t *testing.T) {
			ln, server := listenFakePulse(t, transport)
			var logBuf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelError}))
			b := New(log, server)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			events := make(chan mixer.Event, 8)
			done := make(chan error, 1)
			go func() { done <- b.Run(ctx, events) }()

			peer := mustAcceptFakePulse(t, ln)
			if _, _, _, err := peer.readAuth(); err != nil {
				t.Fatal(err)
			}
			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run err = %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("Backend.Run did not return promptly after canceling stalled dial")
			}
			peer.requireClosed(t)
			if logBuf.Len() != 0 {
				t.Errorf("unexpected error logs on canceled dial: %s", logBuf.String())
			}
		})
	}
}

// List honors ctx cancellation during both connection setup and subsequent
// listing requests, closing the socket immediately (CFG-10, ADR 0003, #338).
func TestCFG10_ListCancelsStalledDialAndRequest(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transport string
		stage     string
	}{
		{"tcp-auth", "tcp", "Auth"},
		{"unix-auth", "unix", "Auth"},
		{"tcp-serverInfo", "tcp", "GetServerInfo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, server := listenFakePulse(t, tc.transport)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			done := make(chan error, 1)
			go func() {
				_, err := List(ctx, server)
				done <- err
			}()

			peer := mustAcceptFakePulse(t, ln)
			seq, _, _, err := peer.readAuth()
			if err != nil {
				t.Fatal(err)
			}
			if tc.stage == "GetServerInfo" {
				if err := peer.replyAuth(seq, 35); err != nil {
					t.Fatal(err)
				}
				seq, _, err := peer.readSetClientName()
				if err != nil {
					t.Fatal(err)
				}
				if err := peer.replySetClientName(seq); err != nil {
					t.Fatal(err)
				}
				op, _, _, err := peer.readRequest()
				if err != nil {
					t.Fatal(err)
				}
				if op != proto.OpGetServerInfo {
					t.Fatalf("opcode = %d, want OpGetServerInfo", op)
				}
			}

			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("List err = %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("List did not return promptly after cancellation")
			}
			peer.requireClosed(t)
		})
	}
}

// Server string parsing matches upstream jfreymuth/pulse/proto v0.1.3 (with
// clean errors instead of upstream's unclosed-'{' panic and empty-filter
// (nil, nil, nil) bugs) (SVC-04, CFG-10, ADR 0003, ADR 0055, #338).
func TestSVC04_ParseServerString(t *testing.T) {
	tests := []struct {
		name    string
		server  string
		want    []pulseEndpoint
		wantErr bool
	}{
		{
			name:   "unix prefix and bare path",
			server: "unix:/home/you/run/pulse/native /var/run/pulse/native",
			want: []pulseEndpoint{
				{network: "unix", addr: "/home/you/run/pulse/native"},
				{network: "unix", addr: "/var/run/pulse/native"},
			},
		},
		{
			name:   "relative unix path passed through unchanged",
			server: "unix:native",
			want:   []pulseEndpoint{{network: "unix", addr: "native"}},
		},
		{
			name:   "tcp prefixes unchanged and bare hosts get default port 4713",
			server: "tcp:192.0.2.1 tcp:192.0.2.2:4714 tcp4:192.0.2.3 tcp4:192.0.2.3:4713 tcp6:2001:db8::1 tcp6:[2001:db8::2]:4715 example.com example.com:4714 2001:db8::3 [2001:db8::4]",
			want: []pulseEndpoint{
				{network: "tcp", addr: "192.0.2.1"},
				{network: "tcp", addr: "192.0.2.2:4714"},
				{network: "tcp4", addr: "192.0.2.3"},
				{network: "tcp4", addr: "192.0.2.3:4713"},
				{network: "tcp6", addr: "2001:db8::1"},
				{network: "tcp6", addr: "[2001:db8::2]:4715"},
				{network: "tcp", addr: "example.com:4713"},
				{network: "tcp", addr: "example.com:4714"},
				{network: "tcp", addr: "[2001:db8::3]:4713"},
				{network: "tcp", addr: "[[2001:db8::4]]:4713"},
			},
		},
		{
			name:   "hostname prefix matches hostname only",
			server: "{other}unix:/nope {0123456789abcdef}unix:/machine-id {myhost}unix:/ok1 {}unix:/ok2",
			want: []pulseEndpoint{
				{network: "unix", addr: "/ok1"},
				{network: "unix", addr: "/ok2"},
			},
		},
		{
			name:    "only non-matching host returns clean error",
			server:  "{other}unix:/nope",
			wantErr: true,
		},
		{
			name:    "unclosed brace on its own returns clean error",
			server:  "{unclosed",
			wantErr: true,
		},
		{
			name:    "bare opening brace returns clean error",
			server:  "{",
			wantErr: true,
		},
		{
			name:    "empty host prefix with no server",
			server:  "{myhost}",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseServerString(tt.server, "myhost")
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseServerString(%q) = %+v, want error", tt.server, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseServerString(%q) error = %v", tt.server, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseServerString(%q) = %+v, want %+v", tt.server, got, tt.want)
			}
		})
	}
}

// Empty server resolution matches upstream jfreymuth/pulse/proto: PULSE_SERVER
// if set (an empty value fails without fallback), otherwise
// $XDG_RUNTIME_DIR/pulse/native (SVC-04, CFG-10, ADR 0003, ADR 0055, #338).
func TestSVC04_ResolveEndpointsEnvOrder(t *testing.T) {
	t.Setenv("PULSE_SERVER", "tcp:192.0.2.10:4713")
	t.Setenv("PULSE_RUNTIME_PATH", "/home/you/pulse-rt")
	t.Setenv("XDG_RUNTIME_DIR", "/home/you/xdg-rt")

	got, err := resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "tcp", addr: "192.0.2.10:4713"}}) {
		t.Fatalf("PULSE_SERVER: got %+v, %v", got, err)
	}

	// PULSE_SERVER set to empty must fail with no valid server, not fall back.
	t.Setenv("PULSE_SERVER", "")
	if got, err := resolveEndpoints(""); err == nil {
		t.Fatalf("empty PULSE_SERVER = %+v, want error (no fallback)", got)
	}

	// Unset PULSE_SERVER uses $XDG_RUNTIME_DIR/pulse/native (ignoring PULSE_RUNTIME_PATH).
	unsetEnv(t, "PULSE_SERVER")
	got, err = resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "unix", addr: "/home/you/xdg-rt/pulse/native"}}) {
		t.Fatalf("XDG_RUNTIME_DIR: got %+v, %v", got, err)
	}

	// Unset XDG_RUNTIME_DIR matches upstream path.Join("", "pulse/native").
	unsetEnv(t, "XDG_RUNTIME_DIR")
	got, err = resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "unix", addr: "pulse/native"}}) {
		t.Fatalf("unset XDG_RUNTIME_DIR: got %+v, %v", got, err)
	}
}

// Cookie lookup matches upstream jfreymuth/pulse/proto: PULSE_COOKIE if set
// (even empty), otherwise $HOME/.config/pulse/cookie; a missing file yields
// 256 zero bytes, and any other read error is returned (SVC-04, ADR 0003,
// ADR 0055, #338).
func TestSVC04_LoadPulseCookieOrder(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	unsetEnv(t, "PULSE_COOKIE")

	// Ignore $XDG_CONFIG_HOME/pulse/cookie and ~/.pulse-cookie (not upstream).
	if err := os.MkdirAll(filepath.Join(xdg, "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "pulse", "cookie"), []byte("xdgcfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".pulse-cookie"), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Missing $HOME/.config/pulse/cookie -> 256 zero bytes.
	got, err := loadPulseCookie()
	if err != nil || len(got) != pulseCookieSize || !bytes.Equal(got, make([]byte, pulseCookieSize)) {
		t.Fatalf("missing default cookie: len=%d err=%v, want 256 zero bytes", len(got), err)
	}

	// $HOME/.config/pulse/cookie is used when PULSE_COOKIE is unset.
	if err := os.MkdirAll(filepath.Join(home, ".config", "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "pulse", "cookie"), []byte("homecfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = loadPulseCookie()
	if err != nil || string(got) != "homecfg" {
		t.Fatalf("default cookie = %q, err = %v; want homecfg", got, err)
	}

	// PULSE_COOKIE set to empty string uses "" (missing -> 256 zero bytes),
	// not $HOME/.config/pulse/cookie.
	t.Setenv("PULSE_COOKIE", "")
	got, err = loadPulseCookie()
	if err != nil || len(got) != pulseCookieSize || !bytes.Equal(got, make([]byte, pulseCookieSize)) {
		t.Fatalf("empty PULSE_COOKIE: got %q (len=%d) err=%v, want 256 zero bytes", got, len(got), err)
	}

	// PULSE_COOKIE wins when set to a readable file.
	pc := filepath.Join(t.TempDir(), "custom-cookie")
	if err := os.WriteFile(pc, []byte("envcookie"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PULSE_COOKIE", pc)
	got, err = loadPulseCookie()
	if err != nil || string(got) != "envcookie" {
		t.Fatalf("PULSE_COOKIE = %q, err = %v; want envcookie", got, err)
	}

	// PULSE_COOKIE pointing to a missing file yields 256 zero bytes.
	t.Setenv("PULSE_COOKIE", filepath.Join(t.TempDir(), "missing-cookie"))
	got, err = loadPulseCookie()
	if err != nil || len(got) != pulseCookieSize || !bytes.Equal(got, make([]byte, pulseCookieSize)) {
		t.Fatalf("missing PULSE_COOKIE: len=%d err=%v, want 256 zero bytes", len(got), err)
	}

	// Non-ENOENT error (EISDIR) is returned instead of zero bytes.
	t.Setenv("PULSE_COOKIE", t.TempDir())
	if got, err := loadPulseCookie(); err == nil {
		t.Fatalf("directory PULSE_COOKIE = %q, want read error", got)
	}
}

// An unreadable cookie file (EACCES) fails that candidate attempt, closes its
// socket, moves on to the next candidate, and returns the permission error if
// nothing connects (SVC-04, ADR 0003, ADR 0055, #338).
func TestSVC04_DialUnreadableCookieMovesToNextCandidate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file mode 0000 permissions")
	}
	cookieFile := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(cookieFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cookieFile, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cookieFile, 0o600) })

	ln1, srv1 := listenFakePulse(t, "tcp")
	ln2, srv2 := listenFakePulse(t, "tcp")
	t.Setenv("PULSE_COOKIE", cookieFile)

	var accepted1, accepted2 atomic.Bool
	peerDone := make(chan error, 1)
	go func() {
		acceptAndExpectClose := func(ln net.Listener, flag *atomic.Bool) error {
			peer, err := acceptFakePulse(ln)
			if err != nil {
				return err
			}
			defer func() { _ = peer.close() }()
			flag.Store(true)
			return peer.expectClosed()
		}
		if err := acceptAndExpectClose(ln1, &accepted1); err != nil {
			peerDone <- err
			return
		}
		peerDone <- acceptAndExpectClose(ln2, &accepted2)
	}()

	k, err := dialWith(t.Context(), srv1+" "+srv2, 2*time.Second, nil)
	if k != nil {
		k.shutdown()
		t.Fatal("dial returned a connection despite unreadable cookie")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("dial err = %v, want os.ErrPermission", err)
	}
	if peerErr := <-peerDone; peerErr != nil {
		t.Errorf("peer: %v", peerErr)
	}
	if !accepted1.Load() || !accepted2.Load() {
		t.Errorf("accepted candidate1=%v candidate2=%v, want both true", accepted1.Load(), accepted2.Load())
	}
}

// PULSE_COOKIE set to empty string uses "" (which does not exist -> 256 zero
// bytes) rather than falling back to $HOME/.config/pulse/cookie (SVC-04, #338).
func TestSVC04_DialEmptyPulseCookieSendsZeroBytes(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "pulse", "cookie"), []byte("homecfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	ln, server := listenFakePulse(t, "tcp")
	t.Setenv("PULSE_COOKIE", "")
	type cookieResult struct {
		cookie []byte
		err    error
	}
	gotCookie := make(chan cookieResult, 1)
	keepOpen := make(chan struct{})
	defer close(keepOpen)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			gotCookie <- cookieResult{err: err}
			return
		}
		defer func() { _ = peer.close() }()
		seq, _, cookie, err := peer.readAuth()
		if err != nil {
			gotCookie <- cookieResult{err: err}
			return
		}
		if err := peer.replyAuth(seq, 35); err != nil {
			gotCookie <- cookieResult{err: err}
			return
		}
		seq, _, err = peer.readSetClientName()
		if err != nil {
			gotCookie <- cookieResult{err: err}
			return
		}
		if err := peer.replySetClientName(seq); err != nil {
			gotCookie <- cookieResult{err: err}
			return
		}
		gotCookie <- cookieResult{cookie: cookie}
		<-keepOpen
	}()

	k, err := dial(t.Context(), server)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer k.shutdown()

	res := <-gotCookie
	if res.err != nil {
		t.Fatalf("peer: %v", res.err)
	}
	want := make([]byte, pulseCookieSize)
	if !bytes.Equal(res.cookie, want) {
		t.Fatalf("Auth cookie with PULSE_COOKIE=\"\" = %q (len %d), want 256 zero bytes", res.cookie, len(res.cookie))
	}
}

// Each server candidate gets its own dial and handshake timeout budget: a
// stalled first candidate (dropped packets or silent handshake) must not starve
// a working second candidate (SVC-04, CFG-10, ADR 0003, ADR 0055, #338).
func TestSVC04_DialFallsBackAfterStalledCandidate(t *testing.T) {
	serveGoodPeer := func(ln net.Listener, errCh chan<- error) {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			errCh <- err
			return
		}
		defer func() { _ = peer.close() }()

		seq, _, _, err := peer.readAuth()
		if err != nil {
			errCh <- err
			return
		}
		if err := peer.replyAuth(seq, 35); err != nil {
			errCh <- err
			return
		}
		seq, _, err = peer.readSetClientName()
		if err != nil {
			errCh <- err
			return
		}
		if err := peer.replySetClientName(seq); err != nil {
			errCh <- err
			return
		}
		op, seq, _, err := peer.readRequest()
		if err != nil {
			errCh <- err
			return
		}
		if op != proto.OpSubscribe {
			errCh <- fmt.Errorf("post-dial opcode = %d, want OpSubscribe (%d)", op, proto.OpSubscribe)
			return
		}
		errCh <- peer.replyEmpty(seq)
	}

	t.Run("stalled-dial-then-working-unix", func(t *testing.T) {
		ln, goodUnix := listenFakePulse(t, "unix")
		peerErr := make(chan error, 1)
		go serveGoodPeer(ln, peerErr)

		var attempts atomic.Int32
		k, err := dialWith(t.Context(), "tcp:192.0.2.10:4713 "+goodUnix, 250*time.Millisecond,
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				attempts.Add(1)
				if network == "tcp" && addr == "192.0.2.10:4713" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			})
		if err != nil {
			t.Fatalf("dialWith failed after stalled first candidate: %v", err)
		}
		defer k.shutdown()

		if got := attempts.Load(); got != 2 {
			t.Errorf("dial attempts = %d, want 2", got)
		}
		if err := k.subscribe(); err != nil {
			t.Errorf("post-dial subscribe failed: %v", err)
		}
		if err := <-peerErr; err != nil {
			t.Errorf("good peer: %v", err)
		}
	})

	t.Run("stalled-handshake-then-working-tcp", func(t *testing.T) {
		stalledLn, stalledServer := listenFakePulse(t, "tcp")
		goodLn, goodServer := listenFakePulse(t, "tcp")

		stalledErr := make(chan error, 1)
		go func() {
			peer, err := acceptFakePulse(stalledLn)
			if err != nil {
				stalledErr <- err
				return
			}
			defer func() { _ = peer.close() }()
			if _, _, _, err := peer.readAuth(); err != nil && !errors.Is(err, io.EOF) {
				stalledErr <- err
				return
			}
			stalledErr <- peer.expectClosed()
		}()

		goodErr := make(chan error, 1)
		go serveGoodPeer(goodLn, goodErr)

		k, err := dialWith(t.Context(), stalledServer+" "+goodServer, 250*time.Millisecond, nil)
		if err != nil {
			t.Fatalf("dialWith failed after stalled handshake candidate: %v", err)
		}
		defer k.shutdown()

		if err := k.subscribe(); err != nil {
			t.Errorf("post-dial subscribe failed: %v", err)
		}
		if err := <-stalledErr; err != nil {
			t.Errorf("stalled peer: %v", err)
		}
		if err := <-goodErr; err != nil {
			t.Errorf("good peer: %v", err)
		}
	})
}

// When all candidates fail (including timeouts) or the caller cancels after an
// earlier candidate failed, dial's error names every tried endpoint and keeps
// earlier errors without ever including the cookie (SVC-04, ADR 0055, #338).
func TestSVC04_DialErrorIncludesEndpointsAndEarlierErrors(t *testing.T) {
	t.Run("timeout-after-earlier-failure", func(t *testing.T) {
		stalledLn, stalledServer := listenFakePulse(t, "tcp")
		const secretCookie = "secret-pulse-cookie-sentinel-do-not-leak"
		cookieFile := filepath.Join(t.TempDir(), "cookie")
		if err := os.WriteFile(cookieFile, []byte(secretCookie), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PULSE_COOKIE", cookieFile)

		stalledErr := make(chan error, 1)
		go func() {
			peer, err := acceptFakePulse(stalledLn)
			if err != nil {
				stalledErr <- err
				return
			}
			defer func() { _ = peer.close() }()
			if _, _, _, err := peer.readAuth(); err != nil && !errors.Is(err, io.EOF) {
				stalledErr <- err
				return
			}
			stalledErr <- peer.expectClosed()
		}()

		errFirst := errors.New("connection refused by first candidate")
		k, err := dialWith(context.Background(), "tcp:192.0.2.10:4713 "+stalledServer, 250*time.Millisecond,
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr == "192.0.2.10:4713" {
					return nil, errFirst
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			})
		if k != nil {
			k.shutdown()
			t.Fatal("dialWith unexpectedly returned a connection")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want context.DeadlineExceeded", err)
		}
		if !errors.Is(err, errFirst) {
			t.Errorf("err = %v, want earlier error %v preserved", err, errFirst)
		}
		msg := err.Error()
		if !strings.Contains(msg, "tcp:192.0.2.10:4713") {
			t.Errorf("err = %q, want first endpoint tcp:192.0.2.10:4713", msg)
		}
		if !strings.Contains(msg, stalledServer) {
			t.Errorf("err = %q, want second endpoint %s", msg, stalledServer)
		}
		if strings.Contains(msg, secretCookie) {
			t.Errorf("err leaked cookie contents: %q", msg)
		}
		if pErr := <-stalledErr; pErr != nil {
			t.Errorf("stalled peer: %v", pErr)
		}
	})

	t.Run("cancel-after-earlier-failure", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		errFirst := errors.New("first candidate refused")
		secondStarted := make(chan struct{})
		var attempts atomic.Int32

		done := make(chan error, 1)
		go func() {
			_, err := dialWith(ctx, "tcp:192.0.2.10:4713 tcp:192.0.2.20:4713 tcp:192.0.2.30:4713", 5*time.Second,
				func(ctx context.Context, _, addr string) (net.Conn, error) {
					attempts.Add(1)
					if addr == "192.0.2.10:4713" {
						return nil, errFirst
					}
					if addr == "192.0.2.20:4713" {
						close(secondStarted)
					}
					<-ctx.Done()
					return nil, ctx.Err()
				})
			done <- err
		}()

		select {
		case <-secondStarted:
		case <-time.After(time.Second):
			t.Fatal("second candidate did not start")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want context.Canceled", err)
			}
			if !errors.Is(err, errFirst) {
				t.Errorf("err = %v, want earlier error %v preserved", err, errFirst)
			}
			msg := err.Error()
			if !strings.Contains(msg, "tcp:192.0.2.10:4713") || !strings.Contains(msg, "tcp:192.0.2.20:4713") {
				t.Errorf("err = %q, want both tried endpoints", msg)
			}
			if strings.Contains(msg, "tcp:192.0.2.30:4713") {
				t.Errorf("err = %q, unexpected third endpoint after cancel", msg)
			}
		case <-time.After(time.Second):
			t.Fatal("dialWith did not return promptly after cancel")
		}
		if got := attempts.Load(); got != 2 {
			t.Errorf("attempts = %d, want 2 (must stop after caller cancel)", got)
		}
	})
}
