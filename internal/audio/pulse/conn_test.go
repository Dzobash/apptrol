package pulse

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// fakePulsePeer scripts the server side of a PulseAudio native connection on a
// private TCP or Unix socket so dial and cancellation tests need no real audio
// daemon or network blackhole (SVC-04, CFG-10, ADR 0003, #338).
type fakePulsePeer struct {
	conn net.Conn
}

func listenFakePulse(t *testing.T, transport string) (net.Listener, string) {
	t.Helper()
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

func acceptFakePulse(t *testing.T, ln net.Listener) *fakePulsePeer {
	t.Helper()
	type deadlineSetter interface{ SetDeadline(time.Time) error }
	if ds, ok := ln.(deadlineSetter); ok {
		if err := ds.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	c, err := ln.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return &fakePulsePeer{conn: c}
}

// readRequest reads one PulseAudio control frame and returns its opcode,
// sequence tag, and remaining tagstruct payload.
func (p *fakePulsePeer) readRequest(t *testing.T) (op uint32, seq uint32, rest []byte) {
	t.Helper()
	var hdr [20]byte
	if _, err := io.ReadFull(p.conn, hdr[:]); err != nil {
		t.Fatalf("read pulse frame header: %v", err)
	}
	length := binary.BigEndian.Uint32(hdr[0:4])
	payload := make([]byte, length)
	if _, err := io.ReadFull(p.conn, payload); err != nil {
		t.Fatalf("read pulse frame payload: %v", err)
	}
	if len(payload) < 10 || payload[0] != 'L' || payload[5] != 'L' {
		t.Fatalf("malformed pulse request payload: %x", payload)
	}
	return binary.BigEndian.Uint32(payload[1:5]), binary.BigEndian.Uint32(payload[6:10]), payload[10:]
}

func (p *fakePulsePeer) readAuth(t *testing.T) (seq uint32, ver uint32, cookie []byte) {
	t.Helper()
	op, seq, rest := p.readRequest(t)
	if op != proto.OpAuth {
		t.Fatalf("opcode = %d, want OpAuth (%d)", op, proto.OpAuth)
	}
	if len(rest) < 10 || rest[0] != 'L' || rest[5] != 'x' {
		t.Fatalf("malformed Auth payload: %x", rest)
	}
	ver = binary.BigEndian.Uint32(rest[1:5])
	n := binary.BigEndian.Uint32(rest[6:10])
	if uint32(len(rest[10:])) < n {
		t.Fatalf("truncated Auth cookie: got %d, want %d", len(rest[10:]), n)
	}
	return seq, ver, rest[10 : 10+n]
}

func (p *fakePulsePeer) replyUint32(t *testing.T, seq, val uint32) {
	t.Helper()
	body := make([]byte, 0, 5)
	body = append(body, 'L')
	body = binary.BigEndian.AppendUint32(body, val)
	p.writeReply(t, seq, body)
}

func (p *fakePulsePeer) replyAuth(t *testing.T, seq, ver uint32) {
	t.Helper()
	p.replyUint32(t, seq, ver)
}

func (p *fakePulsePeer) replySetClientName(t *testing.T, seq, clientIndex uint32) {
	t.Helper()
	p.replyUint32(t, seq, clientIndex)
}

func (p *fakePulsePeer) replyEmpty(t *testing.T, seq uint32) {
	t.Helper()
	p.writeReply(t, seq, nil)
}

func (p *fakePulsePeer) writeReply(t *testing.T, seq uint32, body []byte) {
	t.Helper()
	payload := make([]byte, 0, 10+len(body))
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, proto.OpReply)
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, seq)
	payload = append(payload, body...)
	var hdr [20]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(hdr[4:8], 0xffffffff)
	if _, err := p.conn.Write(hdr[:]); err != nil {
		t.Fatalf("write pulse header: %v", err)
	}
	if _, err := p.conn.Write(payload); err != nil {
		t.Fatalf("write pulse payload: %v", err)
	}
}

func (p *fakePulsePeer) requireClosed(t *testing.T) {
	t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := p.conn.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Errorf("peer read after cancellation = %v, want io.EOF (client must close socket)", err)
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

				peer := acceptFakePulse(t, ln)
				seq, _, _ := peer.readAuth(t)
				if phase == "SetClientName" {
					peer.replyAuth(t, seq, 35)
					op, _, _ := peer.readRequest(t)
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
				k, err := dialWith(context.Background(), server, 40*time.Millisecond, nil)
				res <- dialResult{k, err}
			}()

			peer := acceptFakePulse(t, ln)
			_, _, _ = peer.readAuth(t)

			select {
			case got := <-res:
				if got.k != nil {
					got.k.shutdown()
					t.Fatal("dial returned a connection after deadline expired")
				}
				if !errors.Is(got.err, context.DeadlineExceeded) {
					t.Errorf("dial err = %v, want context.DeadlineExceeded", got.err)
				}
			case <-time.After(time.Second):
				t.Fatal("dial did not return promptly when deadline expired")
			}
			peer.requireClosed(t)
		})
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
	t.Setenv("PULSE_COOKIE", cookieFile)
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	for _, transport := range []string{"tcp", "unix"} {
		t.Run(transport, func(t *testing.T) {
			ln, goodServer := listenFakePulse(t, transport)
			badUnix := "unix:" + filepath.Join(t.TempDir(), "missing.sock")
			serverList := "{other.example.com}unix:/nonexistent " + badUnix + " {" + host + "}" + goodServer

			done := make(chan struct{})
			go func() {
				defer close(done)
				peer := acceptFakePulse(t, ln)
				seq, ver, cookie := peer.readAuth(t)
				if ver != 32 {
					t.Errorf("Auth version = %d, want 32", ver)
				}
				if !bytes.Equal(cookie, wantCookie) {
					t.Errorf("Auth cookie = %q, want %q", cookie, wantCookie)
				}
				// Reply with an older version to confirm version negotiation.
				peer.replyAuth(t, seq, 28)

				op, seq, _ := peer.readRequest(t)
				if op != proto.OpSetClientName {
					t.Errorf("opcode = %d, want OpSetClientName (%d)", op, proto.OpSetClientName)
					return
				}
				peer.replySetClientName(t, seq, 1)

				// Answer one post-dial request to prove the setup deadline and
				// cancellation hook were cleared before dial returned.
				op, seq, _ = peer.readRequest(t)
				if op != proto.OpSubscribe {
					t.Errorf("post-dial opcode = %d, want OpSubscribe (%d)", op, proto.OpSubscribe)
					return
				}
				peer.replyEmpty(t, seq)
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
			<-done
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

			peer := acceptFakePulse(t, ln)
			_, _, _ = peer.readAuth(t)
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

			peer := acceptFakePulse(t, ln)
			seq, _, _ := peer.readAuth(t)
			if tc.stage == "GetServerInfo" {
				peer.replyAuth(t, seq, 35)
				op, seq, _ := peer.readRequest(t)
				if op != proto.OpSetClientName {
					t.Fatalf("opcode = %d, want OpSetClientName", op)
				}
				peer.replySetClientName(t, seq, 1)
				op, _, _ = peer.readRequest(t)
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

// Server string parsing preserves PulseAudio transport prefixes, default port
// 4713, {host} filters and fallback order (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_ParseServerString(t *testing.T) {
	t.Setenv("PULSE_RUNTIME_PATH", "")
	t.Setenv("XDG_RUNTIME_DIR", "/home/you/run")

	hostIDs := []string{"myhost", "0123456789abcdef"}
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
			name:   "relative unix path uses XDG_RUNTIME_DIR",
			server: "unix:native",
			want:   []pulseEndpoint{{network: "unix", addr: "/home/you/run/pulse/native"}},
		},
		{
			name:   "tcp variants with and without ports",
			server: "tcp:192.0.2.1 tcp:192.0.2.2:4714 tcp4:192.0.2.3 tcp6:2001:db8::1 tcp6:[2001:db8::2]:4715 example.com [2001:db8::3]",
			want: []pulseEndpoint{
				{network: "tcp", addr: "192.0.2.1:4713"},
				{network: "tcp", addr: "192.0.2.2:4714"},
				{network: "tcp4", addr: "192.0.2.3:4713"},
				{network: "tcp6", addr: "[2001:db8::1]:4713"},
				{network: "tcp6", addr: "[2001:db8::2]:4715"},
				{network: "tcp", addr: "example.com:4713"},
				{network: "tcp", addr: "[2001:db8::3]:4713"},
			},
		},
		{
			name:   "host and machine-id prefix filtering",
			server: "{other}unix:/nope {myhost}unix:/ok1 {0123456789abcdef}tcp:192.0.2.1",
			want: []pulseEndpoint{
				{network: "unix", addr: "/ok1"},
				{network: "tcp", addr: "192.0.2.1:4713"},
			},
		},
		{
			name:    "only non-matching host",
			server:  "{other}unix:/nope",
			wantErr: true,
		},
		{
			name:    "invalid empty unix and tcp",
			server:  "unix: tcp: {unclosed",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseServerString(tt.server, hostIDs)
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

// Empty server resolution checks PULSE_SERVER, then PULSE_RUNTIME_PATH, then
// XDG_RUNTIME_DIR (SVC-04, CFG-10, ADR 0003, #338).
func TestSVC04_ResolveEndpointsEnvOrder(t *testing.T) {
	t.Setenv("PULSE_SERVER", "tcp:192.0.2.10:4713")
	t.Setenv("PULSE_RUNTIME_PATH", "/home/you/pulse-rt")
	t.Setenv("XDG_RUNTIME_DIR", "/home/you/xdg-rt")

	got, err := resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "tcp", addr: "192.0.2.10:4713"}}) {
		t.Fatalf("PULSE_SERVER: got %+v, %v", got, err)
	}

	t.Setenv("PULSE_SERVER", "")
	got, err = resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "unix", addr: "/home/you/pulse-rt/native"}}) {
		t.Fatalf("PULSE_RUNTIME_PATH: got %+v, %v", got, err)
	}

	t.Setenv("PULSE_RUNTIME_PATH", "")
	got, err = resolveEndpoints("")
	if err != nil || !reflect.DeepEqual(got, []pulseEndpoint{{network: "unix", addr: "/home/you/xdg-rt/pulse/native"}}) {
		t.Fatalf("XDG_RUNTIME_DIR: got %+v, %v", got, err)
	}
}

// Cookie lookup preserves PULSE_COOKIE, XDG_CONFIG_HOME/pulse/cookie,
// ~/.config/pulse/cookie, ~/.pulse-cookie, and a 256-byte zero fallback
// (SVC-04, ADR 0003, #338).
func TestSVC04_LoadPulseCookieOrder(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("PULSE_COOKIE", "")

	// Missing everywhere -> 256 zero bytes.
	if got := loadPulseCookie(); len(got) != pulseCookieSize || !bytes.Equal(got, make([]byte, pulseCookieSize)) {
		t.Fatalf("missing cookie: len=%d, want 256 zero bytes", len(got))
	}

	// Legacy ~/.pulse-cookie.
	if err := os.WriteFile(filepath.Join(home, ".pulse-cookie"), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPulseCookie(); string(got) != "legacy" {
		t.Fatalf("legacy cookie = %q, want legacy", got)
	}

	// ~/.config/pulse/cookie wins over ~/.pulse-cookie.
	if err := os.MkdirAll(filepath.Join(home, ".config", "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "pulse", "cookie"), []byte("homecfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPulseCookie(); string(got) != "homecfg" {
		t.Fatalf("home config cookie = %q, want homecfg", got)
	}

	// $XDG_CONFIG_HOME/pulse/cookie wins when set.
	if err := os.MkdirAll(filepath.Join(xdg, "pulse"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "pulse", "cookie"), []byte("xdgcfg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPulseCookie(); string(got) != "xdgcfg" {
		t.Fatalf("xdg config cookie = %q, want xdgcfg", got)
	}

	// PULSE_COOKIE wins when set and readable.
	pc := filepath.Join(t.TempDir(), "custom-cookie")
	if err := os.WriteFile(pc, []byte("envcookie"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PULSE_COOKIE", pc)
	if got := loadPulseCookie(); string(got) != "envcookie" {
		t.Fatalf("PULSE_COOKIE = %q, want envcookie", got)
	}

	// PULSE_COOKIE pointing to a missing file falls back to 256 zero bytes
	// rather than silently reading another cookie file.
	t.Setenv("PULSE_COOKIE", filepath.Join(t.TempDir(), "missing-cookie"))
	if got := loadPulseCookie(); len(got) != pulseCookieSize || !bytes.Equal(got, make([]byte, pulseCookieSize)) {
		t.Fatalf("missing PULSE_COOKIE: len=%d, want 256 zero bytes", len(got))
	}
}
