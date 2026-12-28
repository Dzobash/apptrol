package pulse

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// pulseClock controls time.Now and time.After in reconnect and resync tests
// so backoff and stableAfter assertions are deterministic without sleeps
// (SVC-04, #339).
type pulseClock struct {
	mu    sync.Mutex
	cur   time.Time
	waits []time.Duration
}

func newPulseClock() *pulseClock {
	return &pulseClock{cur: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
}

func (c *pulseClock) install(b *Backend) {
	b.now = c.now
	b.after = c.after
}

func (c *pulseClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *pulseClock) advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	c.mu.Unlock()
}

func (c *pulseClock) after(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	t := c.cur.Add(d)
	c.cur = t
	c.mu.Unlock()
	ch := make(chan time.Time, 1)
	ch <- t
	return ch
}

func (c *pulseClock) recordedWaits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

func (p *fakePulsePeer) replyServerInfo(seq uint32, pkgName, pkgVer, defSink, defSource string) error {
	var body []byte
	addStr := func(s string) {
		if s == "" {
			body = append(body, 'N')
			return
		}
		body = append(body, 't')
		body = append(body, s...)
		body = append(body, 0)
	}
	addStr(pkgName)
	addStr(pkgVer)
	addStr("user")
	addStr("host")
	// SampleSpec: 'a', format(1), channels(1), rate(4)
	body = append(body, 'a', 3, 2)
	body = binary.BigEndian.AppendUint32(body, 48000)
	addStr(defSink)
	addStr(defSource)
	body = append(body, 'L')
	body = binary.BigEndian.AppendUint32(body, 0) // cookie
	// ChannelMap: 'm', channels(1), pos...
	body = append(body, 'm', 2, 1, 2)
	return p.writeReply(seq, body)
}

func (p *fakePulsePeer) sendSubscribeEvent(ev proto.SubscriptionEventType, index uint32) error {
	payload := make([]byte, 0, 20)
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, proto.OpSubscribeEvent)
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, 0xffffffff)
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, uint32(ev))
	payload = append(payload, 'L')
	payload = binary.BigEndian.AppendUint32(payload, index)
	var hdr [20]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(hdr[4:8], 0xffffffff)
	if _, err := p.conn.Write(hdr[:]); err != nil {
		return err
	}
	_, err := p.conn.Write(payload)
	return err
}

func (p *fakePulsePeer) completeHandshake() error {
	seq, _, _, err := p.readAuth()
	if err != nil {
		return err
	}
	if err := p.replyAuth(seq, 35); err != nil {
		return err
	}
	seq, _, err = p.readSetClientName()
	if err != nil {
		return err
	}
	return p.replySetClientName(seq)
}

func (p *fakePulsePeer) replyMicSource(seq uint32, muted bool) error {
	const (
		name = "mic"
		desc = "Test Mic"
	)
	var body []byte
	addStr := func(s string) {
		if s == "" {
			body = append(body, 'N')
			return
		}
		body = append(body, 't')
		body = append(body, s...)
		body = append(body, 0)
	}
	addU32 := func(v uint32) {
		body = append(body, 'L')
		body = binary.BigEndian.AppendUint32(body, v)
	}
	addU64 := func(v uint64) {
		body = append(body, 'U')
		body = binary.BigEndian.AppendUint64(body, v)
	}
	addBool := func(b bool) {
		if b {
			body = append(body, '1')
		} else {
			body = append(body, '0')
		}
	}
	addU32(1)                      // SourceIndex
	addStr(name)                   // SourceName
	addStr(desc)                   // Device
	body = append(body, 'a', 3, 1) // SampleSpec: s16le, 1 ch, 48000 Hz
	body = binary.BigEndian.AppendUint32(body, 48000)
	body = append(body, 'm', 1, 0) // ChannelMap: 1 ch (mono)
	addU32(proto.Undefined)        // OwnerModuleIndex
	body = append(body, 'v', 1)    // ChannelVolumes: 1 ch
	body = binary.BigEndian.AppendUint32(body, uint32(proto.VolumeNorm))
	addBool(muted)          // Mute
	addU32(proto.Undefined) // MonitorSourceIndex (not a monitor)
	addStr("")              // MonitorSourceName
	addU64(0)               // Latency
	addStr("pipewire")      // Driver
	addU32(0)               // Flags
	// PropList with device.description
	body = append(body, 'P')
	addStr("device.description")
	descBytes := append([]byte(desc), 0)
	addU32(uint32(len(descBytes)))
	body = append(body, 'x')
	body = binary.BigEndian.AppendUint32(body, uint32(len(descBytes)))
	body = append(body, descBytes...)
	body = append(body, 'N') // end of PropList
	addU64(0)                // ConfiguredLatency
	body = append(body, 'V') // BaseVolume
	body = binary.BigEndian.AppendUint32(body, uint32(proto.VolumeNorm))
	addU32(0)                   // State
	addU32(0)                   // NVolumeSteps
	addU32(proto.Undefined)     // CardIndex
	addU32(0)                   // Ports (0)
	addStr("")                  // ActivePortName
	body = append(body, 'B', 0) // Formats (0)
	return p.writeReply(seq, body)
}

func (p *fakePulsePeer) answerSnapshotRequest(op, seq uint32, defSink, defSource string) error {
	switch op {
	case proto.OpSubscribe:
		return p.replyEmpty(seq)
	case proto.OpGetServerInfo:
		return p.replyServerInfo(seq, "PipeWire", "1.6.0", defSink, defSource)
	case proto.OpGetSinkInputInfoList, proto.OpGetSourceInfoList, proto.OpGetSinkInfoList:
		return p.replyEmpty(seq)
	default:
		return fmt.Errorf("unexpected opcode %d during snapshot", op)
	}
}

// A request that exceeds requestTimeout fails only that request and keeps the
// connection open; a late reply arriving afterwards is matched by sequence tag
// and never delivered to a newer request. A real socket closure still marks
// the connection lost (SVC-04, ADR 0003, #339).
func TestSVC04_RequestTimeoutKeepsConnectionUpAndIgnoresLateReply(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	peerReady := make(chan *fakePulsePeer, 1)
	peerErr := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerErr <- err
			return
		}
		if err := peer.completeHandshake(); err != nil {
			_ = peer.close()
			peerErr <- err
			return
		}
		peerReady <- peer
		peerErr <- nil
	}()

	k, err := dial(t.Context(), server)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer k.shutdown()
	if err := <-peerErr; err != nil {
		t.Fatalf("peer handshake: %v", err)
	}
	peer := <-peerReady
	defer func() { _ = peer.close() }()

	k.setTimeout(40 * time.Millisecond)

	// Slow read times out; late reply arrives interleaved with the next read.
	seq1Ch := make(chan uint32, 1)
	serveDone := make(chan error, 1)
	go func() {
		_, seq1, _, err := peer.readRequest()
		if err != nil {
			serveDone <- err
			return
		}
		seq1Ch <- seq1
		_, seq2, _, err := peer.readRequest()
		if err != nil {
			serveDone <- err
			return
		}
		// Send the late reply for seq1 before answering seq2.
		if err := peer.replyServerInfo(seq1, "LATE", "0", "late-sink", "late-src"); err != nil {
			serveDone <- err
			return
		}
		serveDone <- peer.replyServerInfo(seq2, "FRESH", "1", "fresh-sink", "fresh-src")
	}()

	info1, err1 := k.serverInfo()
	if !errors.Is(err1, context.DeadlineExceeded) {
		t.Fatalf("slow serverInfo err = %v, want context.DeadlineExceeded", err1)
	}
	if info1 != nil {
		t.Fatalf("slow serverInfo returned non-nil reply %+v on error", info1)
	}
	select {
	case <-k.closed:
		t.Fatal("connection was marked lost on request timeout")
	default:
	}
	<-seq1Ch

	k.setTimeout(500 * time.Millisecond)
	info2, err2 := k.serverInfo()
	if err := <-serveDone; err != nil {
		t.Fatalf("peer: %v", err)
	}
	if err2 != nil {
		t.Fatalf("second serverInfo err = %v, want nil", err2)
	}
	if info2.PackageName != "FRESH" || info2.DefaultSinkName != "fresh-sink" {
		t.Fatalf("second serverInfo = %+v, want FRESH / fresh-sink (late reply leaked)", info2)
	}

	// Real socket closure still ends the connection.
	_ = peer.close()
	if _, err := k.serverInfo(); err == nil {
		t.Fatal("serverInfo succeeded after peer closed socket")
	}
	select {
	case <-k.closed:
	case <-time.After(time.Second):
		t.Fatal("connection was not marked lost after socket closed")
	}
}

type failReadConn struct {
	net.Conn
	fail chan error
}

func (c *failReadConn) Read(p []byte) (int, error) {
	select {
	case err := <-c.fail:
		return 0, err
	default:
		return c.Conn.Read(p)
	}
}

// A non-EOF socket read error on an established connection marks k.closed even
// though proto.Client only emits ConnectionClosed on io.EOF (SVC-04, #339).
func TestSVC04_NonEOFReadErrorMarksConnectionLost(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	keepOpen := make(chan struct{})
	defer close(keepOpen)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			return
		}
		<-keepOpen
	}()

	var wrapped *failReadConn
	k, err := dialWith(t.Context(), server, 2*time.Second, func(ctx context.Context, network, addr string) (net.Conn, error) {
		nc, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		wrapped = &failReadConn{Conn: nc, fail: make(chan error, 1)}
		return wrapped, nil
	})
	if err != nil {
		t.Fatalf("dialWith: %v", err)
	}
	defer k.shutdown()

	// Wake the blocked Read with a non-EOF error (closing via a deadline
	// interrupted by our injected error).
	wrapped.fail <- errors.New("connection reset by peer")
	_ = wrapped.SetReadDeadline(time.Now().Add(-time.Second))

	select {
	case <-k.closed:
	case <-time.After(time.Second):
		t.Fatal("non-EOF read error did not mark connection lost")
	}
	if k.isPerRequestError(context.DeadlineExceeded) {
		t.Fatal("isPerRequestError returned true after readLoop failed")
	}
}

// A timed-out read during a live session keeps the connection up (no AudioLost)
// and triggers a resync that reads the missed change so Apptrol is not left
// with stale state (SVC-04, #339).
func TestSVC04_TimedOutReadSchedulesResyncWithoutDroppingSession(t *testing.T) {
	testReadResync(t, false)
}

// A refusal during event handling also leaves an observation missing, so
// the same session must re-read it without claiming a timeout (SVC-04).
func TestSVC04_ServerErrorSchedulesResyncWithoutDroppingSession(t *testing.T) {
	testReadResync(t, true)
}

func testReadResync(t *testing.T, refuse bool) {
	t.Helper()
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	b.retryMin, b.retryMax = 20*time.Millisecond, 100*time.Millisecond

	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		// Initial subscribe + serverInfo + 4 snapshot requests (streams, sources, sinks, serverInfo).
		for range 6 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-old", "mic-old"); err != nil {
				peerDone <- err
				return
			}
		}
		// Notify a server default change, then refuse or ignore the read.
		if err := peer.sendSubscribeEvent(proto.EventServer|proto.EventChange, 0); err != nil {
			peerDone <- err
			return
		}
		op, seq, _, err := peer.readRequest()
		if err != nil {
			peerDone <- err
			return
		}
		if op != proto.OpGetServerInfo {
			peerDone <- fmt.Errorf("event op = %d, want OpGetServerInfo", op)
			return
		}
		if refuse {
			body := binary.BigEndian.AppendUint32([]byte{'L'}, uint32(proto.ErrAccessDenied))
			if err := peer.writeResponse(proto.OpError, seq, body); err != nil {
				peerDone <- err
				return
			}
		}
		// Now answer the scheduled resync with the new default output.
		for range 4 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-new", "mic-old"); err != nil {
				peerDone <- err
				return
			}
		}
		peerDone <- nil
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	var dials atomic.Int32
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			dials.Add(1)
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(40 * time.Millisecond)
			return k, nil
		}, b.session)
	}()

	// Startup AudioLost, then initial AudioSnapshot.
	if ev := <-out; ev != (mixer.AudioLost{}) {
		t.Fatalf("ev 1 = %#v, want AudioLost", ev)
	}
	snap1, ok := (<-out).(mixer.AudioSnapshot)
	if !ok || snap1.DefaultOutput != "sink-old" {
		t.Fatalf("ev 2 = %#v, want AudioSnapshot with DefaultOutput=sink-old", snap1)
	}

	// Resync must emit a fresh AudioSnapshot with sink-new and NO AudioLost in between.
	select {
	case ev := <-out:
		snap2, ok := ev.(mixer.AudioSnapshot)
		if !ok || snap2.DefaultOutput != "sink-new" || snap2.Resync == nil {
			t.Fatalf("ev 3 = %#v, want AudioSnapshot with DefaultOutput=sink-new (no AudioLost)", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for resync snapshot; logs:\n%s", logs.String())
	}

	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}
	if got := dials.Load(); got != 1 {
		t.Errorf("dials = %d, want 1 (connection must stay up)", got)
	}
	want := logattr.ErrAudioTimeout
	if refuse {
		want = logattr.ErrAudioApply
	}
	if !strings.Contains(logs.String(), want) || (refuse && strings.Contains(logs.String(), logattr.ErrAudioTimeout)) {
		t.Errorf("expected %s in logs:\n%s", want, logs.String())
	}
}

// The first stalled write may have landed. A later one skipped during
// backoff cannot have landed. Neither is an echo expectation, and the fresh
// read replaces any expectations from before the stall (SVC-04, INPUT-04,
// PRIO-02, ADR 0020).
func TestSVC04_StreamWritesAcrossResync(t *testing.T) {
	for _, tc := range []struct {
		name  string
		read  float64
		retry bool
	}{
		{"unanswered duck missed", 0.5, true},
		{"unanswered duck applied", 0.25, true},
		{"outside adjustment", 0.08, false},
		{"outside matches skipped write", 0.1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New(quietLog(), "")
			b.cur = &conn{}
			b.channels = map[uint32]int{7: 2}
			b.recordVolumeWant(7, 0.8)
			b.noteLevel(7, 0.5)
			b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
			write := mixer.SetStreamVolume{StreamID: 7, Volume: 0.25}
			if err := b.Apply(write); !errors.Is(err, context.DeadlineExceeded) || !b.outsideStreamVolume(7, 0.25) {
				t.Fatalf("unanswered write recorded as successful: %v", err)
			}
			write.Volume = 0.1
			if err := b.Apply(write); !errors.Is(err, ErrNotConnected) {
				t.Fatalf("second write = %v, want ErrNotConnected", err)
			}
			s := StreamInfo{Stream: mixer.Stream{ID: 7}, Volume: tc.read, Channels: 2}
			r := b.resyncVolumes([]StreamInfo{s}, nil, true)
			rs := r.Streams[7]
			if r.Through != 2 || !rs.Missed || rs.MissedSince != 1 || rs.Retry != tc.retry || len(b.missed) != 0 {
				t.Fatalf("recovery = %+v, missed = %v", r, b.missed)
			}
			// A queued notification reads the same level as the snapshot.
			if evs := streamUpdate(s.Stream, false, tc.read, true, false, s, b.outsideStreamMute, b.outsideStreamVolume); len(evs) != 0 {
				t.Fatalf("snapshot repeated as outside change: %v", evs)
			}
			if !b.outsideStreamVolume(7, 0.8) {
				t.Fatal("old expected echo hid an outside adjustment after resync")
			}
			b.cur.resyncPending.Store(false)
			b.streamWrite = func(uint32, int, float64) error { return nil }
			if err := b.Apply(write); err != nil || b.outsideStreamVolume(7, write.Volume) {
				t.Fatalf("successful write after resync lost its echo: %v", err)
			}
		})
	}
}

// If the server stops answering entirely while keeping the socket open, resync
// retries back off towards retryMax, extra events are drained without extra
// RPCs, and warnings are logged once per silence episode with repeats at debug
// (SVC-04, #339).
func TestSVC04_SustainedRequestTimeoutsBackOffWithBoundedLogs(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	b.retryMin, b.retryMax = 500*time.Millisecond, 2*time.Second

	clock := newPulseClock()
	b.now = clock.now
	// Gate each resync wait so we can verify backoff values cleanly without sleeping.
	waitCh := make(chan time.Duration, 16)
	releaseWait := make(chan struct{}, 16)
	b.after = func(d time.Duration) <-chan time.Time {
		clock.mu.Lock()
		clock.waits = append(clock.waits, d)
		tNow := clock.cur.Add(d)
		clock.cur = tNow
		clock.mu.Unlock()
		waitCh <- d
		ch := make(chan time.Time, 1)
		go func() {
			<-releaseWait
			ch <- tNow
		}()
		return ch
	}

	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		for range 6 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic-1"); err != nil {
				peerDone <- err
				return
			}
		}
		// Trigger 1 event timeout, then ignore 3 resync attempts (streams()),
		// sending extra subscribe events in between that must be drained.
		if err := peer.sendSubscribeEvent(proto.EventServer|proto.EventChange, 0); err != nil {
			peerDone <- err
			return
		}
		for i := range 4 {
			if _, _, _, err := peer.readRequest(); err != nil {
				peerDone <- err
				return
			}
			if i == 0 {
				// Burst extra events while resync is pending; none may trigger handle RPCs.
				for range 5 {
					if err := peer.sendSubscribeEvent(proto.EventServer|proto.EventChange, 0); err != nil {
						peerDone <- err
						return
					}
				}
			}
		}
		// Now server recovers and answers the 4th resync cleanly.
		for range 4 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-recovered", "mic-1"); err != nil {
				peerDone <- err
				return
			}
		}
		peerDone <- nil
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(30 * time.Millisecond)
			return k, nil
		}, b.session)
	}()

	<-out // AudioLost at startup
	<-out // initial AudioSnapshot

	var gotWaits []time.Duration
	for range 4 {
		select {
		case d := <-waitCh:
			gotWaits = append(gotWaits, d)
			releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for resync backoff %d; got %v\nlogs:\n%s", len(gotWaits)+1, gotWaits, logs.String())
		}
	}

	select {
	case ev := <-out:
		snap, ok := ev.(mixer.AudioSnapshot)
		if !ok || snap.DefaultOutput != "sink-recovered" {
			t.Fatalf("ev after recovery = %#v, want AudioSnapshot(sink-recovered)", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for recovery snapshot\nlogs:\n%s", logs.String())
	}

	cancel()
	close(releaseWait)
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}

	wantWaits := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 2 * time.Second}
	if !slices.Equal(gotWaits, wantWaits) {
		t.Errorf("resync waits = %v, want %v", gotWaits, wantWaits)
	}
	var warnCount, debugCount int
	for line := range strings.Lines(logs.String()) {
		if !strings.Contains(line, logattr.ErrAudioTimeout) {
			continue
		}
		if strings.Contains(line, "level=WARN") {
			warnCount++
		} else if strings.Contains(line, "level=DEBUG") {
			debugCount++
		}
	}
	if warnCount != 1 || debugCount != 3 {
		t.Errorf("audio_request_timed_out logs: WARN=%d DEBUG=%d, want WARN=1 DEBUG=3\nlogs:\n%s", warnCount, debugCount, logs.String())
	}
}

// A timed-out write fails only that request, keeps the connection up, and is
// never remembered as done (echo expectations, guard read/owedMute state,
// output balance written vector, and output read-back are all left untouched).
// Microphone mute is never assumed muted after an unanswered write
// (SVC-04, INPUT-09, OUT-05, OUT-15, ADR 0051, #339).
func TestSVC04_TimedOutWritesAreNotRememberedAsDone(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	keepOpen := make(chan struct{})
	var closeKeepOpen sync.Once
	defer closeKeepOpen.Do(func() { close(keepOpen) })
	peerErr := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerErr <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerErr <- err
			return
		}
		// Read 5 write requests and stay silent so every one times out.
		for range 5 {
			if _, _, _, err := peer.readRequest(); err != nil {
				peerErr <- err
				return
			}
		}
		<-keepOpen
		peerErr <- nil
	}()

	k, err := dial(t.Context(), server)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer k.shutdown()
	k.setTimeout(30 * time.Millisecond)

	b := New(quietLog(), server)
	b.cur = k
	b.channels = map[uint32]int{7: 2}
	b.devChans = map[string]int{"mic": 1}
	b.outChans = map[string]int{"spk": 2}
	b.outBalance = map[string]*outputBalance{
		"spk": {index: 1, positions: proto.ChannelMap{1, 2}, ratios: []float64{1, 0.5}},
	}
	b.guards = map[uint32]*guard{7: newGuardNow()}
	b.devGuard = map[string]*guard{"mic": {until: time.Now().Add(newGuard), read: ptr(0.8), readMuted: ptr(false), owedMute: true}}
	b.outGuard = map[string]*guard{"spk": {until: time.Now().Add(newGuard), read: ptr(0.8), readMuted: ptr(false)}}
	b.muteWant = map[uint32]muteWant{}
	b.devMuteWant = map[string]muteWant{}
	b.outMuteWant = map[string]muteWant{}

	actions := []mixer.Action{
		mixer.SetDeviceMute{Device: "mic", Muted: true},
		mixer.SetDeviceVolume{Device: "mic", Volume: 0.4},
		mixer.SetOutputMute{Device: "spk", Muted: true},
		mixer.SetOutputVolume{Device: "spk", Volume: 0.5},
		mixer.SetStreamMute{StreamID: 7, Muted: true},
	}
	for _, a := range actions {
		k.resyncPending.Store(false)
		if err := b.Apply(a); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Apply(%T) = %v, want context.DeadlineExceeded", a, err)
		}
		if !k.resyncPending.Load() {
			t.Fatalf("Apply(%T) timeout did not mark resyncPending", a)
		}
	}
	// While a resync is pending, further writes fail fast with ErrNotConnected
	// instead of blocking for requestTimeout (SVC-04, #339).
	start := time.Now()
	if err := b.Apply(mixer.SetDeviceMute{Device: "mic", Muted: true}); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Apply while resyncPending = %v, want ErrNotConnected", err)
	}
	if elapsed := time.Since(start); elapsed >= 20*time.Millisecond {
		t.Errorf("Apply while resyncPending blocked for %v, want immediate return", elapsed)
	}

	// Connection stayed open across all 5 timed-out writes.
	select {
	case <-k.closed:
		t.Fatal("connection was marked lost after timed-out writes")
	default:
	}

	// Microphone mute: never remembered as own echo or assumed muted.
	if _, ok := b.devMuteWant["mic"]; ok {
		t.Error("timed-out SetDeviceMute left devMuteWant entry")
	}
	if g := b.devGuard["mic"]; *g.readMuted || !g.owedMute || *g.read != 0.8 {
		t.Errorf("timed-out mic writes altered guard read state: read=%v readMuted=%v owedMute=%v", *g.read, *g.readMuted, g.owedMute)
	}

	// Output mute & volume: never remembered as own echo, read, written, or scheduled for read-back.
	if _, ok := b.outMuteWant["spk"]; ok {
		t.Error("timed-out SetOutputMute left outMuteWant entry")
	}
	if g := b.outGuard["spk"]; *g.readMuted || *g.read != 0.8 {
		t.Errorf("timed-out output writes altered guard read state: read=%v readMuted=%v", *g.read, *g.readMuted)
	}
	if len(b.outBalance["spk"].written) != 0 {
		t.Errorf("timed-out SetOutputVolume recorded balance.written = %v", b.outBalance["spk"].written)
	}
	if len(b.recheck) != 0 {
		t.Errorf("timed-out output writes scheduled %d recheck reads", len(b.recheck))
	}

	// Stream mute: never remembered as own echo.
	if _, ok := b.muteWant[7]; ok {
		t.Error("timed-out SetStreamMute left muteWant entry")
	}

	closeKeepOpen.Do(func() { close(keepOpen) })
	if err := <-peerErr; err != nil {
		t.Fatalf("peer: %v", err)
	}
}

// Reconnect waits grow from retryMin towards retryMax instead of resetting on
// every dial, and reset (along with error-level audio_connection_lost logging)
// only after an established session stays up for stableAfter. A timeout during
// the initial snapshot ends that attempt and backs off (SVC-04, #339).
func TestSVC04_ReconnectBacksOffUntilSessionIsStable(t *testing.T) {
	countLost := func(s string) (errCount, dbgCount int) {
		for line := range strings.Lines(s) {
			if !strings.Contains(line, logattr.ErrAudioLost) {
				continue
			}
			if strings.Contains(line, "level=ERROR") {
				errCount++
			} else if strings.Contains(line, "level=DEBUG") {
				dbgCount++
			}
		}
		return errCount, dbgCount
	}

	t.Run("repeated short sessions back off and log repeats at debug until stable", func(t *testing.T) {
		var logs syncBuf
		b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 5*time.Second, 5*time.Second
		clock := newPulseClock()
		clock.install(b)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		attempt := 0
		connect := func(context.Context, string) (*conn, error) {
			attempt++
			return &conn{closed: make(chan struct{}), close: func() error { return nil }}, nil
		}
		session := func(_ context.Context, _ *conn, _ chan<- mixer.Event, onReady func()) error {
			switch attempt {
			case 1:
				// Dies before establishment even though stableAfter elapses -> never resets.
				clock.advance(b.stableAfter + time.Second)
				return errors.New("initial snapshot timed out")
			case 2, 3, 4, 5:
				// Establishes, then breaks before stableAfter -> keeps backing off.
				onReady()
				clock.advance(b.stableAfter - time.Millisecond)
				return errLost
			case 6:
				// Runs for stableAfter, then breaks -> resets backoff and logs ERROR again.
				onReady()
				clock.advance(b.stableAfter)
				return errLost
			case 7:
				cancel()
				return ctx.Err()
			default:
				t.Fatalf("unexpected attempt %d", attempt)
				return nil
			}
		}

		if err := b.runWith(ctx, make(chan mixer.Event, 16), connect, session); !errors.Is(err, context.Canceled) {
			t.Fatalf("runWith = %v, want context.Canceled", err)
		}
		wantWaits := []time.Duration{
			500 * time.Millisecond,
			time.Second,
			2 * time.Second,
			4 * time.Second,
			5 * time.Second,
			500 * time.Millisecond, // reset after stable attempt 6
		}
		if got := clock.recordedWaits(); !slices.Equal(got, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", got, wantWaits)
		}
		errCount, dbgCount := countLost(logs.String())
		if errCount != 2 || dbgCount != 4 {
			t.Errorf("audio_connection_lost logs: ERROR=%d DEBUG=%d, want ERROR=2 DEBUG=4\nlogs:\n%s",
				errCount, dbgCount, logs.String())
		}
	})

	t.Run("real session timeout during initial snapshot backs off and stable session resets", func(t *testing.T) {
		ln, server := listenFakePulse(t, "tcp")
		var logs syncBuf
		b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 5*time.Second, 5*time.Second
		clock := newPulseClock()
		clock.install(b)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		out := make(chan mixer.Event, 16)
		ready := make(chan struct{}, 2)
		peerCh := make(chan *fakePulsePeer, 2)

		peerDone := make(chan error, 1)
		go func() {
			// Attempt 1: handshake + subscribe + serverInfo succeed, then initial streams() times out.
			peer1, err := acceptFakePulse(ln)
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer1.completeHandshake(); err != nil {
				_ = peer1.close()
				peerDone <- err
				return
			}
			for range 2 { // subscribe, serverInfo
				op, seq, _, err := peer1.readRequest()
				if err != nil {
					_ = peer1.close()
					peerDone <- err
					return
				}
				if err := peer1.answerSnapshotRequest(op, seq, "s", "m"); err != nil {
					_ = peer1.close()
					peerDone <- err
					return
				}
			}
			// Read streams() request and stay silent so initial snapshot times out.
			if _, _, _, err := peer1.readRequest(); err != nil {
				_ = peer1.close()
				peerDone <- err
				return
			}
			if err := peer1.expectClosed(); err != nil {
				_ = peer1.close()
				peerDone <- err
				return
			}
			_ = peer1.close()

			// Attempts 2 and 3: complete handshake and initial snapshot, then hand peer to test.
			for range 2 {
				peer, err := acceptFakePulse(ln)
				if err != nil {
					peerDone <- err
					return
				}
				if err := peer.completeHandshake(); err != nil {
					_ = peer.close()
					peerDone <- err
					return
				}
				for range 6 {
					op, seq, _, err := peer.readRequest()
					if err != nil {
						_ = peer.close()
						peerDone <- err
						return
					}
					if err := peer.answerSnapshotRequest(op, seq, "s", "m"); err != nil {
						_ = peer.close()
						peerDone <- err
						return
					}
				}
				peerCh <- peer
			}
			peerDone <- nil
		}()

		var attempts atomic.Int32
		runDone := make(chan error, 1)
		go func() {
			runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
				if attempts.Add(1) == 4 {
					cancel()
					return nil, context.Canceled
				}
				k, err := dial(ctx, srv)
				if err != nil {
					return nil, err
				}
				k.setTimeout(40 * time.Millisecond)
				return k, nil
			}, func(ctx context.Context, k *conn, out chan<- mixer.Event, onReady func()) error {
				return b.session(ctx, k, out, func() {
					onReady()
					ready <- struct{}{}
				})
			})
		}()

		// Startup AudioLost, then AudioLost after attempt 1's initial-snapshot timeout (wait 500ms).
		if ev := <-out; ev != (mixer.AudioLost{}) {
			t.Fatalf("ev 1 = %#v, want AudioLost", ev)
		}
		if ev := <-out; ev != (mixer.AudioLost{}) {
			t.Fatalf("ev 2 = %#v, want AudioLost after initial snapshot timeout", ev)
		}

		// Attempt 2: established, drops before stableAfter -> wait grows to 1s (DEBUG).
		<-ready
		p2 := <-peerCh
		clock.advance(b.stableAfter - time.Millisecond)
		_ = p2.close()

		// Attempt 3: established, stays up for stableAfter -> wait resets to 500ms (ERROR).
		<-ready
		p3 := <-peerCh
		clock.advance(b.stableAfter)
		_ = p3.close()

		if err := <-runDone; !errors.Is(err, context.Canceled) {
			t.Fatalf("runWith = %v, want context.Canceled", err)
		}
		if err := <-peerDone; err != nil {
			t.Fatalf("peer: %v", err)
		}

		wantWaits := []time.Duration{
			500 * time.Millisecond, // after attempt 1 initial-snapshot timeout
			time.Second,            // after attempt 2 short session
			500 * time.Millisecond, // reset after attempt 3 stable session
		}
		if got := clock.recordedWaits(); !slices.Equal(got, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", got, wantWaits)
		}
		errCount, dbgCount := countLost(logs.String())
		if errCount != 2 || dbgCount != 1 {
			t.Errorf("audio_connection_lost logs: ERROR=%d DEBUG=%d, want ERROR=2 DEBUG=1\nlogs:\n%s",
				errCount, dbgCount, logs.String())
		}
	})
}

// A timed-out Apply write (here SetDeviceMute on a microphone) signals the live
// session to resync without dropping the connection; the resulting
// AudioSnapshot clears the mixer's sent-mute cache so the mixer emits a second
// SetDeviceMute and reconciles the server state (SVC-04, ADR 0051 §3.1, #339).
func TestSVC04_TimedOutWriteTriggersResyncAndReappliesMicMute(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	b.retryMin, b.retryMax = 20*time.Millisecond, 100*time.Millisecond

	var muteWrites atomic.Int32
	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		answerSnap := func() error {
			for range 4 {
				op, seq, _, err := peer.readRequest()
				if err != nil {
					return err
				}
				if op == proto.OpGetSourceInfoList {
					if err := peer.replyMicSource(seq, false); err != nil {
						return err
					}
					continue
				}
				if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic"); err != nil {
					return err
				}
			}
			return nil
		}
		// Subscribe + initial serverInfo + initial snapshot.
		for range 2 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic"); err != nil {
				peerDone <- err
				return
			}
		}
		if err := answerSnap(); err != nil {
			peerDone <- err
			return
		}
		// First SetSourceMute (the initial unmute or user mute) — let's handle
		// initial SetSourceMute(false) from mixer's AudioSnapshot cleanly, then
		// drop the user's SetSourceMute(true) so it times out!
		for {
			op, seq, rest, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if op == proto.OpSetSourceMute {
				// PulseAudio SetSourceMute payload ends with '1' (true) or '0' (false).
				muted := len(rest) > 0 && rest[len(rest)-1] == '1'
				if !muted {
					if err := peer.replyEmpty(seq); err != nil {
						peerDone <- err
						return
					}
					continue
				}
				if muteWrites.Add(1) == 1 {
					// Drop the first mute write so Apply times out, then serve the scheduled resync!
					if err := answerSnap(); err != nil {
						peerDone <- err
						return
					}
					continue
				}
				// Second mute write (re-emitted by mixer after resync): succeed!
				peerDone <- peer.replyEmpty(seq)
				return
			}
			peerDone <- fmt.Errorf("unexpected opcode %d", op)
			return
		}
	}()

	setup := mixer.Setup{
		Layout: "default",
		Targets: map[string]mixer.Target{
			"mic": {Name: "Mic", Kind: mixer.Input, Match: []string{"mic"}},
		},
		Assignments: map[mixer.Control]string{
			{Kind: mixer.Slider, Column: 1}: "mic",
		},
	}
	m := mixer.New(setup, mixer.State{})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	var dials atomic.Int32
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			dials.Add(1)
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(40 * time.Millisecond)
			return k, nil
		}, b.session)
	}()

	<-out // startup AudioLost
	snap1 := <-out
	for _, a := range m.Handle(snap1) {
		switch a.(type) {
		case mixer.SetDeviceMute, mixer.KeepDevice:
			if err := b.Apply(a); err != nil {
				t.Fatalf("initial Apply(%T): %v", a, err)
			}
		}
	}

	// Press M1: mixer emits SetDeviceMute(mic, true) and caches deviceMuteSent["mic"]=true.
	var firstMute mixer.SetDeviceMute
	found := false
	for _, a := range m.Handle(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1}) {
		if sm, ok := a.(mixer.SetDeviceMute); ok {
			firstMute, found = sm, true
		}
	}
	if !found || !firstMute.Muted {
		t.Fatalf("M1 did not emit SetDeviceMute(true); got %+v (found=%v)", firstMute, found)
	}
	if err := b.Apply(firstMute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first SetDeviceMute Apply = %v, want context.DeadlineExceeded", err)
	}
	// While resync is pending, another write fails fast with ErrNotConnected.
	if err := b.Apply(firstMute); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("second Apply while resync pending = %v, want ErrNotConnected", err)
	}

	// Resync must emit a fresh AudioSnapshot (no AudioLost), causing mixer to
	// clear deviceMuteSent and emit SetDeviceMute(mic, true) again.
	var snap2 mixer.AudioSnapshot
	select {
	case ev := <-out:
		var ok bool
		snap2, ok = ev.(mixer.AudioSnapshot)
		if !ok {
			t.Fatalf("event after timed-out write = %#v, want AudioSnapshot (no AudioLost)", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for resync AudioSnapshot; logs:\n%s", logs.String())
	}

	reapplied := false
	for _, a := range m.Handle(snap2) {
		if sm, ok := a.(mixer.SetDeviceMute); ok && sm.Device == "mic" && sm.Muted {
			if err := b.Apply(sm); err != nil {
				t.Fatalf("re-applied SetDeviceMute failed: %v", err)
			}
			reapplied = true
		}
	}
	if !reapplied {
		t.Fatal("mixer did not re-emit SetDeviceMute(mic, true) after resync AudioSnapshot")
	}

	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}
	if got := dials.Load(); got != 1 {
		t.Errorf("dials = %d, want 1 (connection must stay up)", got)
	}
	if got := muteWrites.Load(); got != 2 {
		t.Errorf("SetSourceMute(true) count = %d, want 2 (initial timeout + resync retry)", got)
	}
}

// On a Unix socket whose peer stops reading completely, filling the socket
// send buffer must hit the per-write deadline (requestTimeout) instead of
// blocking Backend.wire forever, end the session cleanly, and allow ctx
// cancellation to return promptly (SVC-04, SVC-05, #339).
func TestSVC04_FrozenPeerWriteDeadlineEndsSessionAndUnblocksCancel(t *testing.T) {
	ln, server := listenFakePulse(t, "unix")
	keepPeer := make(chan struct{})
	defer close(keepPeer)
	peerReady := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerReady <- err
			return
		}
		defer func() { _ = peer.close() }()
		if uc, ok := peer.conn.(*net.UnixConn); ok {
			_ = uc.SetReadBuffer(4096)
		}
		if err := peer.completeHandshake(); err != nil {
			peerReady <- err
			return
		}
		for range 6 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerReady <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic-1"); err != nil {
				peerReady <- err
				return
			}
		}
		peerReady <- nil
		// Stop reading completely while keeping the socket open.
		<-keepPeer
	}()

	b := New(quietLog(), server)
	b.retryMin, b.retryMax = time.Second, time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	var curConn atomic.Pointer[conn]
	var dials atomic.Int32
	runDone := make(chan error, 1)
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			if dials.Add(1) > 1 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(30 * time.Millisecond)
			curConn.Store(k)
			return k, nil
		}, b.session)
	}()

	<-out // startup AudioLost
	if ev := <-out; !isAudioSnapshot(ev) {
		t.Fatalf("ev 2 = %#v, want AudioSnapshot", ev)
	}
	if err := <-peerReady; err != nil {
		t.Fatalf("peer setup: %v", err)
	}

	k := curConn.Load()
	// Shrink Unix socket buffers so the kernel send buffer fills in a few
	// requests, reproducing a peer that stops reading completely.
	if uc, ok := k.tracked.conn.(*net.UnixConn); ok {
		_ = uc.SetWriteBuffer(4096)
	}
	// Fill the Unix socket send buffer with valid ~500-byte SetSourceMute
	// requests until trackingRW.Write hits its 30 ms write deadline and closes
	// the socket.
	longName := strings.Repeat("m", 500)
	var writeFailed error
	for range 2048 {
		start := time.Now()
		err := k.setSourceMute(longName, true)
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("request blocked for %v (> 500ms) on frozen peer", elapsed)
		}
		if err != nil && !isRequestTimeout(err) {
			writeFailed = err
			break
		}
	}
	if writeFailed == nil {
		t.Fatal("writes to frozen peer never hit write deadline")
	}

	// Session must detect the broken write and emit AudioLost.
	select {
	case ev := <-out:
		if ev != (mixer.AudioLost{}) {
			t.Fatalf("ev after write deadline = %#v, want AudioLost", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("session did not emit AudioLost after write deadline")
	}

	// Canceling ctx returns Run promptly.
	cancel()
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("runWith = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Backend.Run did not return promptly after ctx cancel")
	}
}

func isAudioSnapshot(ev mixer.Event) bool {
	_, ok := ev.(mixer.AudioSnapshot)
	return ok
}

// When one request kind keeps timing out while resyncs succeed (partial
// slowness), resync backoff and WARN suppression must NOT reset after each
// successful resync; they reset only after stableAfter without a timeout
// following a successful resync (SVC-04, #339).
func TestSVC04_PartialSlownessBacksOffResyncUntilStable(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 5*time.Second, 5*time.Second

	clock := newPulseClock()
	// nowReads reports every read of the fake clock, in the order the session
	// makes them. A reported read has already captured its value, so once the
	// test has consumed a report, advancing the clock cannot change what that
	// read returned (SVC-04, #339).
	nowReads := make(chan struct{}, 64)
	b.now = func() time.Time {
		t := clock.now()
		nowReads <- struct{}{}
		return t
	}
	waitRead := func(what string) {
		t.Helper()
		select {
		case <-nowReads:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for the %s clock read", what)
		}
	}
	waitCh := make(chan time.Duration, 16)
	releaseWait := make(chan struct{}, 16)
	b.after = func(d time.Duration) <-chan time.Time {
		clock.mu.Lock()
		clock.waits = append(clock.waits, d)
		tNow := clock.cur.Add(d)
		clock.cur = tNow
		clock.mu.Unlock()
		waitCh <- d
		ch := make(chan time.Time, 1)
		go func() {
			<-releaseWait
			ch <- tNow
		}()
		return ch
	}

	nextEvent := make(chan struct{}, 8)
	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		for range 6 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic-1"); err != nil {
				peerDone <- err
				return
			}
		}
		// 6 cycles: each sends EventSinkSinkInput, drops its GetSinkInputInfo so
		// handle times out, then answers the full 4-request resync cleanly!
		for range 6 {
			<-nextEvent
			if err := peer.sendSubscribeEvent(proto.EventSinkSinkInput|proto.EventChange, 42); err != nil {
				peerDone <- err
				return
			}
			// Drop handle's GetSinkInputInfo.
			if _, _, _, err := peer.readRequest(); err != nil {
				peerDone <- err
				return
			}
			// Answer the scheduled resync cleanly.
			for range 4 {
				op, seq, _, err := peer.readRequest()
				if err != nil {
					peerDone <- err
					return
				}
				if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic-1"); err != nil {
					peerDone <- err
					return
				}
			}
		}
		peerDone <- nil
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Unbuffered: a snapshot send blocks until the test receives it, so the
	// receive happens before the session's next clock read — the one that
	// records recoveredAt after the send returns (SVC-04, #339).
	out := make(chan mixer.Event)
	runDone := make(chan error, 1)
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(30 * time.Millisecond)
			return k, nil
		}, b.session)
	}()

	<-out                             // startup AudioLost
	waitRead("initial resync")        // resync reads the clock at its start
	waitRead("initial resyncVolumes") // resyncVolumes reads the clock
	<-out                             // initial AudioSnapshot
	waitRead("onReady")               // markEstablished reads the clock after the snapshot

	var gotWaits []time.Duration
	for i := range 6 {
		if i == 5 {
			// After cycle 5's successful resync, let stableAfter elapse cleanly.
			// Safe here only because the previous cycle ended by waiting for the
			// clock read that records recoveredAt (SVC-04, #339).
			clock.advance(b.stableAfter)
		}
		nextEvent <- struct{}{}
		waitRead("event") // the events case reads the clock before handle
		select {
		case d := <-waitCh:
			gotWaits = append(gotWaits, d)
			releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatalf("cycle %d: timed out waiting for resync backoff", i+1)
		}
		waitRead("resyncAgain")   // resyncAgain reads the clock before the resync
		waitRead("resync")        // resync reads the clock at its start
		waitRead("resyncVolumes") // resyncVolumes reads the clock
		select {
		case ev := <-out:
			if !isAudioSnapshot(ev) {
				t.Fatalf("cycle %d: ev = %#v, want AudioSnapshot", i+1, ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("cycle %d: timed out waiting for resync snapshot", i+1)
		}
		// The snapshot is sent before the session records recoveredAt, so
		// receiving it does not yet mean recoveredAt is recorded. Wait for the
		// read that follows the snapshot — recoveredAt = now() — before any
		// further clock advance (SVC-04, #339).
		waitRead("recoveredAt")
	}

	cancel()
	close(releaseWait)
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}

	wantWaits := []time.Duration{
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		4 * time.Second,
		5 * time.Second,
		500 * time.Millisecond, // reset only after stableAfter elapsed after resync 5
	}
	if !slices.Equal(gotWaits, wantWaits) {
		t.Errorf("partial-slowness resync waits = %v, want %v", gotWaits, wantWaits)
	}
	var warnCount, debugCount int
	for line := range strings.Lines(logs.String()) {
		if !strings.Contains(line, logattr.ErrAudioTimeout) {
			continue
		}
		if strings.Contains(line, "level=WARN") {
			warnCount++
		} else if strings.Contains(line, "level=DEBUG") {
			debugCount++
		}
	}
	if warnCount != 2 || debugCount != 4 {
		t.Errorf("audio_request_timed_out logs: WARN=%d DEBUG=%d, want WARN=2 DEBUG=4\nlogs:\n%s", warnCount, debugCount, logs.String())
	}
}

// A late change notification (echo) from a timed-out mute write must be
// drained even when session already received the event and was waiting on
// Backend.wire while Apply timed out. Otherwise the echo would be classified
// as an outside change and undo a newer mute press (SVC-04, MUTE-07,
// ADR 0051 §3.1, #339).
func TestSVC04_LateEchoOfTimedOutMuteWriteIsDrainedBeforeResync(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	b := New(quietLog(), server)
	b.retryMin, b.retryMax = 20*time.Millisecond, 100*time.Millisecond

	var micMuted atomic.Bool
	micMuted.Store(true)
	var finalMute atomic.Bool
	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		answerSnap := func() error {
			for range 4 {
				op, seq, _, err := peer.readRequest()
				if err != nil {
					return err
				}
				if op == proto.OpGetSourceInfoList {
					if err := peer.replyMicSource(seq, micMuted.Load()); err != nil {
						return err
					}
					continue
				}
				if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic"); err != nil {
					return err
				}
			}
			return nil
		}
		// Subscribe + initial serverInfo + initial snapshot (mic starts muted).
		for range 2 {
			op, seq, _, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic"); err != nil {
				peerDone <- err
				return
			}
		}
		if err := answerSnap(); err != nil {
			peerDone <- err
			return
		}
		// Initial snapshot's SetSourceMute(true) from mixer: acknowledge.
		op, seq, rest, err := peer.readRequest()
		if err != nil {
			peerDone <- err
			return
		}
		if op != proto.OpSetSourceMute || len(rest) == 0 || rest[len(rest)-1] != '1' {
			peerDone <- fmt.Errorf("initial write op=%d rest=%x, want SetSourceMute(true)", op, rest)
			return
		}
		if err := peer.replyEmpty(seq); err != nil {
			peerDone <- err
			return
		}

		// User presses M1 to unmute: server applies it (micMuted=false) and
		// emits the source change event IMMEDIATELY while withholding the reply
		// so Apply times out while session is waiting at b.wire.Lock()!
		op, _, rest, err = peer.readRequest()
		if err != nil {
			peerDone <- err
			return
		}
		if op != proto.OpSetSourceMute || len(rest) == 0 || rest[len(rest)-1] != '0' {
			peerDone <- fmt.Errorf("unmute write op=%d rest=%x, want SetSourceMute(false)", op, rest)
			return
		}
		micMuted.Store(false)
		if err := peer.sendSubscribeEvent(proto.EventSource|proto.EventChange, 1); err != nil {
			peerDone <- err
			return
		}

		// Serve either an erroneous GetSourceInfo (if the bug lets the echo
		// through!) or the scheduled resync's 4-request snapshot.
		for {
			op, seq, rest, err := peer.readRequest()
			if err != nil {
				peerDone <- err
				return
			}
			switch op {
			case proto.OpGetSourceInfo:
				// The buggy path reads the unmuted source after Apply timed out!
				if err := peer.replyMicSource(seq, micMuted.Load()); err != nil {
					peerDone <- err
					return
				}
			case proto.OpGetSinkInputInfoList:
				if err := peer.replyEmpty(seq); err != nil {
					peerDone <- err
					return
				}
				// Remaining 3 resync requests: sources, sinks, serverInfo.
				for range 3 {
					op, seq, _, err := peer.readRequest()
					if err != nil {
						peerDone <- err
						return
					}
					if op == proto.OpGetSourceInfoList {
						if err := peer.replyMicSource(seq, micMuted.Load()); err != nil {
							return
						}
						continue
					}
					if err := peer.answerSnapshotRequest(op, seq, "sink-1", "mic"); err != nil {
						peerDone <- err
						return
					}
				}
			case proto.OpSetSourceMute:
				muted := len(rest) > 0 && rest[len(rest)-1] == '1'
				finalMute.Store(muted)
				peerDone <- peer.replyEmpty(seq)
				return
			default:
				peerDone <- fmt.Errorf("unexpected opcode %d", op)
				return
			}
		}
	}()

	setup := mixer.Setup{
		Layout: "default",
		Targets: map[string]mixer.Target{
			"mic": {Name: "Mic", Kind: mixer.Input, Match: []string{"mic"}},
		},
		Assignments: map[mixer.Control]string{
			{Kind: mixer.Slider, Column: 1}: "mic",
		},
	}
	// Start with mic muted in saved state.
	m := mixer.New(setup, mixer.State{
		Muted: map[mixer.Control]bool{{Kind: mixer.Slider, Column: 1}: true},
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			k, err := dial(ctx, srv)
			if err != nil {
				return nil, err
			}
			k.setTimeout(40 * time.Millisecond)
			return k, nil
		}, b.session)
	}()

	<-out // startup AudioLost
	snap1 := <-out
	for _, a := range m.Handle(snap1) {
		switch a.(type) {
		case mixer.SetDeviceMute, mixer.KeepDevice:
			if err := b.Apply(a); err != nil {
				t.Fatalf("initial Apply(%T): %v", a, err)
			}
		}
	}

	// Step 1: M1 unmutes -> SetDeviceMute(mic, false) times out while its echo
	// arrives in k.events and blocks session at b.wire.Lock().
	var unmuteAct mixer.SetDeviceMute
	for _, a := range m.Handle(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1}) {
		if sm, ok := a.(mixer.SetDeviceMute); ok {
			unmuteAct = sm
		}
	}
	if unmuteAct.Muted {
		t.Fatal("first M1 press did not emit unmute")
	}
	if err := b.Apply(unmuteAct); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unmute Apply = %v, want context.DeadlineExceeded", err)
	}

	// Step 2: User presses M1 again to mute during the stall -> fails fast with
	// ErrNotConnected, while mixer's wanted state is muted=true.
	var muteAct mixer.SetDeviceMute
	for _, a := range m.Handle(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1}) {
		if sm, ok := a.(mixer.SetDeviceMute); ok {
			muteAct = sm
		}
	}
	if !muteAct.Muted {
		t.Fatal("second M1 press did not emit mute")
	}
	if err := b.Apply(muteAct); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("mute Apply during resyncPending = %v, want ErrNotConnected", err)
	}

	// Step 3: Process events from session until resync's AudioSnapshot arrives.
	// Any DeviceMuteChanged{Muted: false} from the late echo would overwrite
	// mixer's mute and cause the resync to re-apply Muted: false!
	var snap2 mixer.AudioSnapshot
	gotSnap := false
	deadline := time.After(2 * time.Second)
	for !gotSnap {
		select {
		case ev := <-out:
			if dmc, ok := ev.(mixer.DeviceMuteChanged); ok {
				t.Fatalf("late echo leaked as outside change: %+v", dmc)
			}
			if s, ok := ev.(mixer.AudioSnapshot); ok {
				snap2 = s
				gotSnap = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for resync AudioSnapshot")
		}
	}

	var reapplied *mixer.SetDeviceMute
	for _, a := range m.Handle(snap2) {
		if sm, ok := a.(mixer.SetDeviceMute); ok && sm.Device == "mic" {
			reapplied = &sm
			if err := b.Apply(sm); err != nil {
				t.Fatalf("re-applied Apply(%+v): %v", sm, err)
			}
		}
	}
	if reapplied == nil || !reapplied.Muted {
		t.Fatalf("re-applied mic mute after resync = %+v, want Muted=true", reapplied)
	}

	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}
	if !finalMute.Load() {
		t.Fatal("server did not receive final SetSourceMute(true); mic was left live")
	}
}

func (p *fakePulsePeer) replySpotifySinkInput(seq, id uint32, vol float64) error {
	var body []byte
	addStr := func(s string) {
		if s == "" {
			body = append(body, 'N')
			return
		}
		body = append(body, 't')
		body = append(body, s...)
		body = append(body, 0)
	}
	addU32 := func(v uint32) {
		body = append(body, 'L')
		body = binary.BigEndian.AppendUint32(body, v)
	}
	addU64 := func(v uint64) {
		body = append(body, 'U')
		body = binary.BigEndian.AppendUint64(body, v)
	}
	addBool := func(b bool) {
		if b {
			body = append(body, '1')
		} else {
			body = append(body, '0')
		}
	}
	const appName = "Spotify"
	cv := channelVolumes(2, vol)
	addU32(id)                     // SinkInputIndex
	addStr(appName)                // MediaName
	addU32(proto.Undefined)        // ModuleIndex
	addU32(proto.Undefined)        // ClientIndex
	addU32(0)                      // SinkIndex
	body = append(body, 'a', 3, 2) // SampleSpec: s16le, 2 ch, 48000 Hz
	body = binary.BigEndian.AppendUint32(body, 48000)
	body = append(body, 'm', 2, 1, 2) // ChannelMap: 2 ch
	body = append(body, 'v', 2)       // ChannelVolumes: 2 ch
	body = binary.BigEndian.AppendUint32(body, uint32(cv[0]))
	body = binary.BigEndian.AppendUint32(body, uint32(cv[1]))
	addU64(0)          // SinkInputLatency
	addU64(0)          // SinkLatency
	addStr("copy")     // ResampleMethod
	addStr("pipewire") // Driver
	addBool(false)     // Muted (ver >= 11)
	// PropList (ver >= 13)
	body = append(body, 'P')
	addStr("application.name")
	nameBytes := append([]byte(appName), 0)
	addU32(uint32(len(nameBytes)))
	body = append(body, 'x')
	body = binary.BigEndian.AppendUint32(body, uint32(len(nameBytes)))
	body = append(body, nameBytes...)
	body = append(body, 'N') // end of PropList
	addBool(false)           // Corked (ver >= 19)
	addBool(true)            // VolumeReadable (ver >= 20)
	addBool(true)            // VolumeWritable (ver >= 20)
	// FormatInfo (ver >= 21): tag 'f', encoding 'B'+byte, PropList 'P'+'N'
	body = append(body, 'f', 'B', 1, 'P', 'N')
	return p.writeReply(seq, body)
}

func parseSetSinkInputVolume(rest []byte) (id uint32, vol float64, err error) {
	// 'L' + uint32(index) + 'v' + uint8(channels) + channels*uint32
	if len(rest) < 7 || rest[0] != 'L' || rest[5] != 'v' {
		return 0, 0, fmt.Errorf("unexpected SetSinkInputVolume payload %x", rest)
	}
	id = binary.BigEndian.Uint32(rest[1:5])
	ch := int(rest[6])
	if ch == 0 || len(rest) < 7+ch*4 {
		return 0, 0, fmt.Errorf("short SetSinkInputVolume payload %x", rest)
	}
	cv := make(proto.ChannelVolumes, ch)
	for i := range ch {
		cv[i] = proto.Volume(binary.BigEndian.Uint32(rest[7+i*4 : 11+i*4]))
	}
	return id, fromChannelVolumes(cv), nil
}

// A control move missed during a stall wins over the level read by the resync,
// with and without talk-over, while a missed talk-over step still gives way to
// an outside adjustment (SVC-04, PRIO-01, PRIO-02, INPUT-04, INPUT-06, #339).
func TestSVC04_ControlMoveDuringStallBeatsOutsideChange(t *testing.T) {
	const streamID = uint32(42)
	const vol10 = 13.0 / 127 // ~10.2 %
	const vol60 = 76.0 / 127 // ~59.8 %

	newSetup := func() mixer.Setup {
		return mixer.Setup{
			Layout: "default",
			Targets: map[string]mixer.Target{
				"spotify": {ID: "spotify", Name: "Spotify", Kind: mixer.App, Match: []string{"spotify"}},
				"mic":     {ID: "mic", Name: "Mic", Kind: mixer.Input, Match: []string{"mic"}, TalkOverVolume: 25},
			},
			Assignments: map[mixer.Control]string{
				{Kind: mixer.Slider, Column: 1}: "spotify",
				{Kind: mixer.Slider, Column: 8}: "mic",
			},
			Buttons: map[mixer.LED]mixer.Button{
				{Button: mixer.ButtonS, Column: 8}: {Mode: mixer.ModeTalkOver},
			},
		}
	}

	applyVolume := func(t *testing.T, b *Backend, acts []mixer.Action) (float64, bool, error) {
		t.Helper()
		var (
			got float64
			set bool
			err error
		)
		for _, a := range acts {
			switch a := a.(type) {
			case mixer.SetStreamVolume:
				got, set = a.Volume, true
				err = b.Apply(a)
			case mixer.SetStreamMute, mixer.SetDeviceMute, mixer.SetDeviceVolume, mixer.KeepDevice, mixer.ReleaseDevice:
				_ = b.Apply(a)
			}
		}
		return got, set, err
	}

	startLive := func(t *testing.T, talkOver bool, startVal int) (
		b *Backend, m *mixer.Mixer, out chan mixer.Event,
		setServerVol func(float64), getServerVol func() float64,
		dropNextRead func(), dropNextWrite func(), notify func(),
		cleanup func(),
	) {
		t.Helper()
		ln, server := listenFakePulse(t, "tcp")
		b = New(quietLog(), server)
		b.retryMin, b.retryMax = 20*time.Millisecond, 100*time.Millisecond

		var (
			srvMu       sync.Mutex
			peerWriteMu sync.Mutex
			srvVol      = 0.50
			dropRead    bool
			dropWrite   bool
			peerDone    = make(chan error, 1)
			peerReadyCh = make(chan *fakePulsePeer, 1)
		)
		withPeerWrite := func(fn func() error) error {
			peerWriteMu.Lock()
			defer peerWriteMu.Unlock()
			return fn()
		}
		setServerVol = func(v float64) {
			srvMu.Lock()
			srvVol = v
			srvMu.Unlock()
		}
		getServerVol = func() float64 {
			srvMu.Lock()
			defer srvMu.Unlock()
			return srvVol
		}
		dropNextRead = func() {
			srvMu.Lock()
			dropRead = true
			srvMu.Unlock()
		}
		dropNextWrite = func() {
			srvMu.Lock()
			dropWrite = true
			srvMu.Unlock()
		}

		go func() {
			peer, err := acceptFakePulse(ln)
			if err != nil {
				peerDone <- err
				return
			}
			defer func() { _ = peer.close() }()
			if err := peer.completeHandshake(); err != nil {
				peerDone <- err
				return
			}
			peerReadyCh <- peer
			for {
				op, seq, rest, err := peer.readRequest()
				if err != nil {
					peerDone <- nil
					return
				}
				switch op {
				case proto.OpSubscribe:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetServerInfo:
					if err := withPeerWrite(func() error { return peer.replyServerInfo(seq, "PipeWire", "1.6.0", "sink-1", "mic") }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSourceInfoList:
					if err := withPeerWrite(func() error { return peer.replyMicSource(seq, false) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInfoList:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInputInfoList:
					srvMu.Lock()
					v := srvVol
					srvMu.Unlock()
					if err := withPeerWrite(func() error { return peer.replySpotifySinkInput(seq, streamID, v) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInputInfo:
					srvMu.Lock()
					drop := dropRead
					dropRead = false
					v := srvVol
					srvMu.Unlock()
					if drop {
						continue // withhold reply so read times out
					}
					if err := withPeerWrite(func() error { return peer.replySpotifySinkInput(seq, streamID, v) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpSetSinkInputVolume:
					gotID, v, err := parseSetSinkInputVolume(rest)
					if err != nil {
						peerDone <- err
						return
					}
					if gotID != streamID {
						peerDone <- fmt.Errorf("SetSinkInputVolume id = %d, want %d", gotID, streamID)
						return
					}
					srvMu.Lock()
					drop := dropWrite
					dropWrite = false
					if !drop {
						srvVol = v
					}
					srvMu.Unlock()
					if drop {
						continue // withhold reply so write times out
					}
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpSetSinkInputMute, proto.OpSetSourceMute, proto.OpSetSourceVolume:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				default:
					peerDone <- fmt.Errorf("unexpected op %d", op)
					return
				}
			}
		}()

		ctx, cancel := context.WithCancel(t.Context())
		out = make(chan mixer.Event, 32)
		runDone := make(chan error, 1)
		go func() {
			runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
				k, err := dial(ctx, srv)
				if err != nil {
					return nil, err
				}
				k.setTimeout(35 * time.Millisecond)
				return k, nil
			}, b.session)
		}()

		peer := <-peerReadyCh
		notify = func() {
			if err := withPeerWrite(func() error { return peer.sendSubscribeEvent(proto.EventSinkSinkInput|proto.EventChange, streamID) }); err != nil {
				t.Errorf("sendSubscribeEvent: %v", err)
			}
		}

		m = mixer.New(newSetup(), mixer.State{
			Positions: map[mixer.Control]int{{Kind: mixer.Slider, Column: 1}: startVal},
		})
		<-out // AudioLost
		snap1 := <-out
		if _, _, err := applyVolume(t, b, m.Handle(snap1)); err != nil {
			t.Fatalf("initial snapshot apply: %v", err)
		}
		if talkOver {
			if _, _, err := applyVolume(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})); err != nil {
				t.Fatalf("talk-over start apply: %v", err)
			}
		}

		cleanup = func() {
			cancel()
			if err := <-runDone; !errors.Is(err, context.Canceled) {
				t.Errorf("runWith = %v, want context.Canceled", err)
			}
			if err := <-peerDone; err != nil {
				t.Errorf("peer: %v", err)
			}
		}
		return b, m, out, setServerVol, getServerVol, dropNextRead, dropNextWrite, notify, cleanup
	}

	waitResync := func(t *testing.T, out chan mixer.Event) mixer.AudioSnapshot {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-out:
				if s, ok := ev.(mixer.AudioSnapshot); ok && s.Resync != nil {
					return s
				}
			case <-deadline:
				t.Fatal("timed out waiting for resync AudioSnapshot")
			}
		}
	}

	waitPending := func(t *testing.T, b *Backend) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			b.mu.Lock()
			k := b.cur
			b.mu.Unlock()
			if k != nil && k.resyncPending.Load() {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("timed out waiting for resyncPending")
	}

	t.Run("without talk-over", func(t *testing.T) {
		b, m, out, setSrv, getSrv, dropRead, _, notify, cleanup := startLive(t, false, 38)
		defer cleanup()

		// Outside program sets 100 %; notification read times out.
		setSrv(1.0)
		dropRead()
		notify()
		waitPending(t, b)

		// User pulls slider to 10 % during the stall.
		_, set, err := applyVolume(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 13}))
		if !set || !errors.Is(err, ErrNotConnected) {
			t.Fatalf("stalled slider move: set=%v err=%v, want set=true ErrNotConnected", set, err)
		}

		snap := waitResync(t, out)
		got, set, err := applyVolume(t, b, m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol10) > 1e-4 {
			t.Fatalf("resync volume = %v (set=%v), want %.4f (10 %%)", got, set, vol10)
		}
		if sv := getSrv(); math.Abs(sv-vol10) > 1e-4 {
			t.Fatalf("server volume = %.4f, want %.4f", sv, vol10)
		}
	})

	t.Run("during talk-over slider below limit", func(t *testing.T) {
		b, m, out, setSrv, getSrv, dropRead, _, notify, cleanup := startLive(t, true, 38)
		defer cleanup()

		setSrv(1.0)
		dropRead()
		notify()
		waitPending(t, b)

		_, set, err := applyVolume(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 13}))
		if !set || !errors.Is(err, ErrNotConnected) {
			t.Fatalf("stalled slider move: set=%v err=%v, want set=true ErrNotConnected", set, err)
		}

		snap := waitResync(t, out)
		got, set, err := applyVolume(t, b, m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol10) > 1e-4 {
			t.Fatalf("resync volume during talk-over = %v (set=%v), want %.4f (10 %%, not 25 %%)", got, set, vol10)
		}
		if sv := getSrv(); math.Abs(sv-vol10) > 1e-4 {
			t.Fatalf("server volume during talk-over = %.4f, want %.4f", sv, vol10)
		}

		// Releasing talk-over must keep 10 %, never return to 100 %.
		relVol, relSet, err := applyVolume(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		if err != nil {
			t.Fatalf("talk-over release apply: %v", err)
		}
		if relSet && math.Abs(relVol-vol10) > 1e-4 {
			t.Fatalf("talk-over release set %.4f, want %.4f (not 100 %%)", relVol, vol10)
		}
		if sv := getSrv(); math.Abs(sv-vol10) > 1e-4 {
			t.Fatalf("server volume after talk-over release = %.4f, want %.4f", sv, vol10)
		}
	})

	t.Run("during talk-over slider above limit", func(t *testing.T) {
		b, m, out, setSrv, getSrv, dropRead, _, notify, cleanup := startLive(t, true, 38)
		defer cleanup()

		setSrv(1.0)
		dropRead()
		notify()
		waitPending(t, b)

		// User moves slider to 60 % during talk-over (25 %): capped at 25 %, restore 60 %.
		_, set, err := applyVolume(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 76}))
		if !set || !errors.Is(err, ErrNotConnected) {
			t.Fatalf("stalled slider move: set=%v err=%v, want set=true ErrNotConnected", set, err)
		}

		snap := waitResync(t, out)
		got, set, err := applyVolume(t, b, m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-0.25) > 1e-4 {
			t.Fatalf("resync volume during talk-over = %v (set=%v), want 0.25", got, set)
		}

		relVol, relSet, err := applyVolume(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		if err != nil {
			t.Fatalf("talk-over release apply: %v", err)
		}
		if !relSet || math.Abs(relVol-vol60) > 1e-4 {
			t.Fatalf("talk-over release = %.4f (set=%v), want %.4f (60 %%, not 100 %%)", relVol, relSet, vol60)
		}
		if sv := getSrv(); math.Abs(sv-vol60) > 1e-4 {
			t.Fatalf("server volume after release = %.4f, want %.4f", sv, vol60)
		}
	})

	t.Run("control move write times out while outside level present", func(t *testing.T) {
		b, m, out, setSrv, getSrv, _, dropWrite, _, cleanup := startLive(t, false, 38)
		defer cleanup()

		setSrv(1.0)
		dropWrite()
		_, set, err := applyVolume(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 13}))
		if !set || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timed-out slider move: set=%v err=%v, want set=true DeadlineExceeded", set, err)
		}

		snap := waitResync(t, out)
		got, set, err := applyVolume(t, b, m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol10) > 1e-4 {
			t.Fatalf("resync volume = %v (set=%v), want %.4f", got, set, vol10)
		}
		if sv := getSrv(); math.Abs(sv-vol10) > 1e-4 {
			t.Fatalf("server volume = %.4f, want %.4f", sv, vol10)
		}
	})

	t.Run("double stall keeps missed control move", func(t *testing.T) {
		b, m, out, setSrv, getSrv, dropRead, dropWrite, notify, cleanup := startLive(t, false, 38)
		defer cleanup()

		setSrv(1.0)
		dropRead()
		notify()
		waitPending(t, b)

		_, _, err := applyVolume(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 13}))
		if !errors.Is(err, ErrNotConnected) {
			t.Fatalf("stalled move err = %v, want ErrNotConnected", err)
		}

		// Resync 1 retries 10 %, but THAT retry write also times out.
		snap1 := waitResync(t, out)
		dropWrite()
		got1, set1, err1 := applyVolume(t, b, m.Handle(snap1))
		if !set1 || math.Abs(got1-vol10) > 1e-4 || !errors.Is(err1, context.DeadlineExceeded) {
			t.Fatalf("resync 1 retry: got=%.4f set=%v err=%v, want %.4f DeadlineExceeded", got1, set1, err1, vol10)
		}

		// Resync 2 still sees 100 % on server and must still apply 10 %.
		snap2 := waitResync(t, out)
		got2, set2, err2 := applyVolume(t, b, m.Handle(snap2))
		if err2 != nil {
			t.Fatalf("resync 2 apply: %v", err2)
		}
		if !set2 || math.Abs(got2-vol10) > 1e-4 {
			t.Fatalf("resync 2 volume = %v (set=%v), want %.4f", got2, set2, vol10)
		}
		if sv := getSrv(); math.Abs(sv-vol10) > 1e-4 {
			t.Fatalf("server volume = %.4f, want %.4f", sv, vol10)
		}
	})

	t.Run("missed talk-over step still gives way to outside change", func(t *testing.T) {
		b, m, out, setSrv, getSrv, _, dropWrite, _, cleanup := startLive(t, false, 76)
		defer cleanup()

		// Talk-over press times out; outside program sets 15 %.
		dropWrite()
		_, set, err := applyVolume(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		if !set || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timed-out talk-over: set=%v err=%v, want set=true DeadlineExceeded", set, err)
		}
		setSrv(0.15)

		snap := waitResync(t, out)
		got, set, err := applyVolume(t, b, m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if set {
			t.Fatalf("resync overwrote outside 15 %% with %.4f", got)
		}
		relVol, relSet, err := applyVolume(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		if err != nil {
			t.Fatalf("release apply: %v", err)
		}
		if relSet {
			t.Fatalf("talk-over release overwrote outside 15 %% with %.4f", relVol)
		}
		if sv := getSrv(); math.Abs(sv-0.15) > 1e-4 {
			t.Fatalf("server volume = %.4f, want 0.15", sv)
		}
	})
}

// A new stream still inside its 3 s guard window keeps its wanted level across
// a resync (timed-out guard read, timed-out guard write, timed-out first write
// with a third server level, or event overflow) and stays guarded only for the
// rest of the original window (SVC-04, PRIO-03, INPUT-06, #339).
func TestSVC04_NewStreamGuardSurvivesResync(t *testing.T) {
	const streamID = uint32(77)
	const vol30 = 38.0 / 127 // ~29.9 %
	const vol60 = 76.0 / 127 // ~59.8 %

	newSetup := func() mixer.Setup {
		return mixer.Setup{
			Layout: "default",
			Targets: map[string]mixer.Target{
				"spotify": {ID: "spotify", Name: "Spotify", Kind: mixer.App, Match: []string{"spotify"}},
				"mic":     {ID: "mic", Name: "Mic", Kind: mixer.Input, Match: []string{"mic"}, TalkOverVolume: 25},
			},
			Assignments: map[mixer.Control]string{
				{Kind: mixer.Slider, Column: 1}: "spotify",
				{Kind: mixer.Slider, Column: 8}: "mic",
			},
			Buttons: map[mixer.LED]mixer.Button{
				{Button: mixer.ButtonS, Column: 8}: {Mode: mixer.ModeTalkOver},
			},
		}
	}

	applyAll := func(t *testing.T, b *Backend, acts []mixer.Action) (float64, bool, error) {
		t.Helper()
		var (
			got float64
			set bool
			err error
		)
		for _, a := range acts {
			switch a := a.(type) {
			case mixer.SetStreamVolume:
				got, set = a.Volume, true
				err = b.Apply(a)
			case mixer.SetStreamMute, mixer.SetDeviceMute, mixer.SetDeviceVolume, mixer.KeepDevice, mixer.ReleaseDevice:
				_ = b.Apply(a)
			}
		}
		return got, set, err
	}

	type harness struct {
		b            *Backend
		m            *mixer.Mixer
		out          chan mixer.Event
		clock        *pulseClock
		sendEvent    func(proto.SubscriptionEventType, uint32) error
		releaseWait  chan struct{}
		waitCh       chan time.Duration
		setStream    func(present bool, vol float64)
		dropNextRead func()
		dropNextWrt  func()
		writeCh      chan float64
		cleanup      func()
	}

	startHarness := func(t *testing.T, sliderVal int, talkOver bool) *harness {
		t.Helper()
		ln, server := listenFakePulse(t, "tcp")
		b := New(quietLog(), server)
		b.retryMin, b.retryMax = 500*time.Millisecond, 5*time.Second

		clock := newPulseClock()
		b.now = clock.now
		waitCh := make(chan time.Duration, 8)
		releaseWait := make(chan struct{}, 8)
		b.after = func(d time.Duration) <-chan time.Time {
			clock.mu.Lock()
			tNow := clock.cur.Add(d)
			clock.cur = tNow
			clock.mu.Unlock()
			waitCh <- d
			ch := make(chan time.Time, 1)
			go func() {
				<-releaseWait
				ch <- tNow
			}()
			return ch
		}

		var (
			srvMu       sync.Mutex
			peerWriteMu sync.Mutex
			hasStream   bool
			srvVol      = 0.50
			dropRead    bool
			dropWrite   bool
			peerDone    = make(chan error, 1)
			peerReady   = make(chan *fakePulsePeer, 1)
			writeCh     = make(chan float64, 16)
		)
		withPeerWrite := func(fn func() error) error {
			peerWriteMu.Lock()
			defer peerWriteMu.Unlock()
			return fn()
		}

		go func() {
			peer, err := acceptFakePulse(ln)
			if err != nil {
				peerDone <- err
				return
			}
			defer func() { _ = peer.close() }()
			if err := peer.completeHandshake(); err != nil {
				peerDone <- err
				return
			}
			peerReady <- peer
			for {
				op, seq, rest, err := peer.readRequest()
				if err != nil {
					peerDone <- nil
					return
				}
				switch op {
				case proto.OpSubscribe:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetServerInfo:
					if err := withPeerWrite(func() error { return peer.replyServerInfo(seq, "PipeWire", "1.6.0", "sink-1", "mic") }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSourceInfoList:
					if err := withPeerWrite(func() error { return peer.replyMicSource(seq, false) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInfoList:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInputInfoList:
					srvMu.Lock()
					present, v := hasStream, srvVol
					srvMu.Unlock()
					if !present {
						if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
							peerDone <- err
							return
						}
					} else if err := withPeerWrite(func() error { return peer.replySpotifySinkInput(seq, streamID, v) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpGetSinkInputInfo:
					srvMu.Lock()
					drop := dropRead
					dropRead = false
					v := srvVol
					srvMu.Unlock()
					if drop {
						continue
					}
					if err := withPeerWrite(func() error { return peer.replySpotifySinkInput(seq, streamID, v) }); err != nil {
						peerDone <- err
						return
					}
				case proto.OpSetSinkInputVolume:
					gotID, v, err := parseSetSinkInputVolume(rest)
					if err != nil {
						peerDone <- err
						return
					}
					if gotID != streamID {
						peerDone <- fmt.Errorf("SetSinkInputVolume id = %d, want %d", gotID, streamID)
						return
					}
					srvMu.Lock()
					drop := dropWrite
					dropWrite = false
					if !drop {
						srvVol = v
					}
					srvMu.Unlock()
					if drop {
						continue
					}
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
					writeCh <- v
				case proto.OpSetSinkInputMute, proto.OpSetSourceMute, proto.OpSetSourceVolume:
					if err := withPeerWrite(func() error { return peer.replyEmpty(seq) }); err != nil {
						peerDone <- err
						return
					}
				default:
					peerDone <- fmt.Errorf("unexpected op %d", op)
					return
				}
			}
		}()

		ctx, cancel := context.WithCancel(t.Context())
		out := make(chan mixer.Event, 32)
		runDone := make(chan error, 1)
		go func() {
			runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
				k, err := dial(ctx, srv)
				if err != nil {
					return nil, err
				}
				k.setTimeout(35 * time.Millisecond)
				return k, nil
			}, b.session)
		}()

		peer := <-peerReady
		m := mixer.New(newSetup(), mixer.State{
			Positions: map[mixer.Control]int{{Kind: mixer.Slider, Column: 1}: sliderVal},
		})
		<-out // AudioLost
		snap1 := <-out
		_, _, _ = applyAll(t, b, m.Handle(snap1))
		if talkOver {
			_, _, _ = applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		}

		return &harness{
			b:     b,
			m:     m,
			out:   out,
			clock: clock,
			sendEvent: func(ev proto.SubscriptionEventType, idx uint32) error {
				return withPeerWrite(func() error { return peer.sendSubscribeEvent(ev, idx) })
			},
			releaseWait: releaseWait,
			waitCh:      waitCh,
			writeCh:     writeCh,
			setStream: func(present bool, vol float64) {
				srvMu.Lock()
				hasStream, srvVol = present, vol
				srvMu.Unlock()
			},
			dropNextRead: func() {
				srvMu.Lock()
				dropRead = true
				srvMu.Unlock()
			},
			dropNextWrt: func() {
				srvMu.Lock()
				dropWrite = true
				srvMu.Unlock()
			},
			cleanup: func() {
				cancel()
				close(releaseWait)
				if err := <-runDone; !errors.Is(err, context.Canceled) {
					t.Errorf("runWith = %v, want context.Canceled", err)
				}
				if err := <-peerDone; err != nil {
					t.Errorf("peer: %v", err)
				}
			},
		}
	}

	appear := func(t *testing.T, h *harness, failFirstWrite bool) {
		t.Helper()
		h.setStream(true, 0.50)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventNew, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent(new): %v", err)
		}
		var ev mixer.Event
		select {
		case ev = <-h.out:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for StreamAdded")
		}
		if _, ok := ev.(mixer.StreamAdded); !ok {
			t.Fatalf("ev = %#v, want StreamAdded", ev)
		}
		if failFirstWrite {
			h.dropNextWrt()
		}
		_, set, err := applyAll(t, h.b, h.m.Handle(ev))
		if !set {
			t.Fatal("StreamAdded did not emit SetStreamVolume")
		}
		if failFirstWrite {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("first write err = %v, want DeadlineExceeded", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("first write apply: %v", err)
		}
		select {
		case <-h.writeCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first server write")
		}
	}

	waitResyncSnap := func(t *testing.T, h *harness, triggerWait bool) mixer.AudioSnapshot {
		t.Helper()
		if triggerWait {
			select {
			case <-h.waitCh:
				h.releaseWait <- struct{}{}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for resync backoff")
			}
		}
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-h.out:
				if s, ok := ev.(mixer.AudioSnapshot); ok && s.Resync != nil {
					return s
				}
			case <-deadline:
				t.Fatal("timed out waiting for resync AudioSnapshot")
			}
		}
	}

	// Verify guard defends before original 3 s deadline and expires afterwards (no new full window).
	checkRemainingWindow := func(t *testing.T, h *harness, wantVol float64, elapsedSoFar time.Duration) {
		t.Helper()
		// Advance to 2.8 s from stream appearance (still inside original 3 s window).
		if d := 2800*time.Millisecond - elapsedSoFar; d > 0 {
			h.clock.advance(d)
		}
		h.setStream(true, 0.80)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent(inside window): %v", err)
		}
		select {
		case v := <-h.writeCh:
			if math.Abs(v-wantVol) > 1e-4 {
				t.Fatalf("guard rewrite inside remaining window = %.4f, want %.4f", v, wantVol)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("guard did not defend stream inside remaining window after resync")
		}

		// Advance past original 3 s window (3.5 s from stream appearance; would still be
		// inside a new 3 s window if resync had reset it!).
		h.clock.advance(700 * time.Millisecond)
		h.setStream(true, 0.85)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent(past window): %v", err)
		}
		select {
		case ev := <-h.out:
			vc, ok := ev.(mixer.StreamVolumeChanged)
			if !ok || math.Abs(vc.Volume-0.85) > 1e-4 {
				t.Fatalf("ev past window = %#v, want StreamVolumeChanged(0.85)", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("guard did not expire at original 3 s deadline (window was reset)")
		}
	}

	// Verify the guard window was NOT extended past 3 s: a later change is
	// reported immediately as an outside change without rewriting the stream.
	checkGuardExpired := func(t *testing.T, h *harness) {
		t.Helper()
		h.setStream(true, 0.85)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent(expired): %v", err)
		}
		select {
		case ev := <-h.out:
			vc, ok := ev.(mixer.StreamVolumeChanged)
			if !ok || math.Abs(vc.Volume-0.85) > 1e-4 {
				t.Fatalf("ev after expired guard = %#v, want StreamVolumeChanged(0.85)", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("guard stayed active after original 3 s window ended (window was extended)")
		}
	}

	t.Run("timed-out guard read inside remaining window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		// Restore at 0.1 s; 2.0 s request timeout + 0.5 s backoff => resync at 2.6 s (still inside 3 s).
		h.clock.advance(100 * time.Millisecond)
		h.setStream(true, 0.80)
		h.dropNextRead()
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout) // account for the 2 s request timeout before resync reads
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false) // t = 2.6 s
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("resync volume = %v (set=%v), want %.4f (30 %%)", got, set, vol30)
		}
		<-h.writeCh
		checkRemainingWindow(t, h, vol30, 2600*time.Millisecond)
	})

	t.Run("timed-out guard read finishing past window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		// Restore at 1.0 s; 2.0 s request timeout + 0.5 s backoff => resync at 3.5 s (past 3 s).
		h.clock.advance(time.Second)
		h.setStream(true, 0.80)
		h.dropNextRead()
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout) // t = 3.5 s when resync runs
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false)
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("resync volume past window = %v (set=%v), want %.4f (30 %%)", got, set, vol30)
		}
		<-h.writeCh
		checkGuardExpired(t, h)
	})

	t.Run("timed-out guard write inside remaining window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		// Restore at 0.1 s; 2.0 s timeout + 0.5 s backoff => resync at 2.6 s (inside 3 s).
		h.clock.advance(100 * time.Millisecond)
		h.setStream(true, 0.80)
		h.dropNextWrt()
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout)
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false) // t = 2.6 s
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("resync volume = %v (set=%v), want %.4f (30 %%)", got, set, vol30)
		}
		<-h.writeCh
		checkRemainingWindow(t, h, vol30, 2600*time.Millisecond)
	})

	t.Run("timed-out guard write whose resync lands after window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		h.clock.advance(time.Second) // t = 1.0 s (inside window)
		h.setStream(true, 0.80)
		h.dropNextWrt() // defend starts inside window and times out (+2 s)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout) // t = 3.5 s (past 3 s window)
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false)
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("resync volume after timed-out guard write = %v (set=%v), want %.4f", got, set, vol30)
		}
		<-h.writeCh
		checkGuardExpired(t, h)
	})

	t.Run("timed-out first write and server restores third level past window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, true) // first write (30 %) starts at t = 0 and times out (+2 s)

		// Server restores a third level (80 %, neither initial 50 % nor 30 %);
		// total stall runs past the 3 s window before the first resync finishes.
		h.clock.advance(requestTimeout + time.Second) // t = 3.0 s; backoff adds 0.5 s => 3.5 s
		h.setStream(true, 0.80)

		snap := waitResyncSnap(t, h, true) // t = 3.5 s (past 3 s window)
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("resync volume = %v (set=%v), want %.4f (30 %%)", got, set, vol30)
		}
		<-h.writeCh
		checkGuardExpired(t, h)
	})

	t.Run("event overflow inside guard window", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		h.clock.advance(time.Second) // t = 1.0 s
		h.setStream(true, 0.80)
		// Trigger an overflow resync without any slow request.
		h.b.mu.Lock()
		k := h.b.cur
		h.b.mu.Unlock()
		k.overflow.Store(true)
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}

		snap := waitResyncSnap(t, h, false) // immediate resync at t = 1.0 s
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-vol30) > 1e-4 {
			t.Fatalf("overflow resync volume = %v (set=%v), want %.4f (30 %%)", got, set, vol30)
		}
		<-h.writeCh
		checkRemainingWindow(t, h, vol30, time.Second)
	})

	t.Run("during talk-over returns to control position past window", func(t *testing.T) {
		h := startHarness(t, 76, true) // slider at 60 %, talk-over active at 25 %
		defer h.cleanup()
		appear(t, h, false) // sets 25 %, restore = 60 %

		// Restore at 1.0 s; 2.0 s timeout + 0.5 s backoff => resync at 3.5 s (past 3 s).
		h.clock.advance(time.Second)
		h.setStream(true, 0.80)
		h.dropNextRead()
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout) // t = 3.5 s
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false)
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if !set || math.Abs(got-0.25) > 1e-4 {
			t.Fatalf("resync volume during talk-over = %v (set=%v), want 0.25", got, set)
		}
		<-h.writeCh

		relVol, relSet, err := applyAll(t, h.b, h.m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		if err != nil {
			t.Fatalf("talk-over release apply: %v", err)
		}
		if !relSet || math.Abs(relVol-vol60) > 1e-4 {
			t.Fatalf("talk-over release = %.4f (set=%v), want %.4f (60 %%, not restored 80 %%)", relVol, relSet, vol60)
		}
		<-h.writeCh
		checkGuardExpired(t, h)
	})

	t.Run("stall starting after guard expired keeps outside change", func(t *testing.T) {
		h := startHarness(t, 38, false)
		defer h.cleanup()
		appear(t, h, false)

		// Advance past the 3 s guard window BEFORE the stall begins.
		h.clock.advance(3500 * time.Millisecond)
		h.setStream(true, 0.80)
		h.dropNextRead()
		if err := h.sendEvent(proto.EventSinkSinkInput|proto.EventChange, streamID); err != nil {
			t.Fatalf("sendSubscribeEvent: %v", err)
		}
		select {
		case <-h.waitCh:
			h.clock.advance(requestTimeout)
			h.releaseWait <- struct{}{}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resync backoff")
		}

		snap := waitResyncSnap(t, h, false)
		got, set, err := applyAll(t, h.b, h.m.Handle(snap))
		if err != nil {
			t.Fatalf("resync apply: %v", err)
		}
		if set {
			t.Fatalf("resync after expired guard overwrote outside 80 %% with %.4f", got)
		}
	})
}

// peerStep is how a scripted peer treats one resync.
type peerStep int

const (
	stayQuiet peerStep = iota // read the first request, never answer
	refuse                    // answer the first request with an error
	answer                    // answer all four requests
)

// serveResyncs answers the initial snapshot, announces a change whose read it
// ignores, so that a resync is due, and then follows steps. After each answered
// resync it ignores another change, so the next step has a resync to act on.
func (p *fakePulsePeer) serveResyncs(steps ...peerStep) error {
	snapshot := func(requests int) error {
		for range requests {
			op, seq, _, err := p.readRequest()
			if err != nil {
				return err
			}
			if err := p.answerSnapshotRequest(op, seq, "sink-1", "mic-1"); err != nil {
				return err
			}
		}
		return nil
	}
	ignoreChange := func() error {
		if err := p.sendSubscribeEvent(proto.EventServer|proto.EventChange, 0); err != nil {
			return err
		}
		_, _, _, err := p.readRequest()
		return err
	}
	if err := p.completeHandshake(); err != nil {
		return err
	}
	if err := snapshot(6); err != nil {
		return err
	}
	if len(steps) == 0 {
		return nil
	}
	if err := ignoreChange(); err != nil {
		return err
	}
	for i, step := range steps {
		if step == answer {
			if err := snapshot(4); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
			if i+1 < len(steps) {
				if err := ignoreChange(); err != nil {
					return fmt.Errorf("step %d: %w", i+1, err)
				}
			}
			continue
		}
		op, seq, _, err := p.readRequest()
		if err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		if op != proto.OpGetSinkInputInfoList {
			return fmt.Errorf("step %d: op = %d, want the first request of a resync", i+1, op)
		}
		if step == refuse {
			body := binary.BigEndian.AppendUint32([]byte{'L'}, uint32(proto.ErrAccessDenied))
			if err := p.writeResponse(proto.OpError, seq, body); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
		}
	}
	return nil
}

// dialQuick is dial with a request timeout short enough for tests.
func dialQuick(ctx context.Context, server string) (*conn, error) {
	k, err := dial(ctx, server)
	if err != nil {
		return nil, err
	}
	k.setTimeout(100 * time.Millisecond)
	return k, nil
}

func nextEvent(t *testing.T, out <-chan mixer.Event, logs *syncBuf) mixer.Event {
	t.Helper()
	select {
	case ev := <-out:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for an event; logs:\n%s", logs.String())
		return nil
	}
}

// countLogs counts the ERROR and DEBUG records of one error type.
func countLogs(logs, errType string) (errs, debugs int) {
	for line := range strings.Lines(logs) {
		switch {
		case !strings.Contains(line, errType):
		case strings.Contains(line, "level=ERROR"):
			errs++
		case strings.Contains(line, "level=DEBUG"):
			debugs++
		}
	}
	return errs, debugs
}

// A server that keeps the socket open but leaves four resyncs in a row
// unanswered counts as lost: the connection is closed, one AudioLost is sent,
// and the reconnect starts from a clean full snapshot with working writes, as
// after any other loss (SVC-04).
func TestSVC04_SilentServerEndsSessionAndReconnects(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	clock := newPulseClock()
	clock.install(b)

	peerDone := make(chan error, 1)
	go func() {
		peerDone <- func() error {
			peer, err := acceptFakePulse(ln)
			if err != nil {
				return err
			}
			defer func() { _ = peer.close() }()
			if err := peer.serveResyncs(stayQuiet, stayQuiet, stayQuiet, stayQuiet); err != nil {
				return err
			}
			if err := peer.expectClosed(); err != nil {
				return err
			}

			again, err := acceptFakePulse(ln)
			if err != nil {
				return err
			}
			// Open until the test ends: closing it here would be a second loss.
			t.Cleanup(func() { _ = again.close() })
			if err := again.completeHandshake(); err != nil {
				return err
			}
			for range 6 {
				op, seq, _, err := again.readRequest()
				if err != nil {
					return err
				}
				if op == proto.OpGetSourceInfoList {
					err = again.replyMicSource(seq, false)
				} else {
					err = again.answerSnapshotRequest(op, seq, "sink-2", "mic")
				}
				if err != nil {
					return err
				}
			}
			// A leaked resync would come before this write.
			op, seq, _, err := again.readRequest()
			if err != nil {
				return err
			}
			if op != proto.OpSetSourceMute {
				return fmt.Errorf("first request after the reconnect: op = %d, want OpSetSourceMute", op)
			}
			return again.replyEmpty(seq)
		}()
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	go func() { runDone <- b.runWith(ctx, out, dialQuick, b.session) }()

	if ev := nextEvent(t, out, &logs); ev != (mixer.AudioLost{}) {
		t.Fatalf("event 1 = %#v, want AudioLost at startup", ev)
	}
	if ev := nextEvent(t, out, &logs); !isAudioSnapshot(ev) {
		t.Fatalf("event 2 = %#v, want AudioSnapshot", ev)
	}
	if ev := nextEvent(t, out, &logs); ev != (mixer.AudioLost{}) {
		t.Fatalf("event 3 = %#v, want AudioLost after four unanswered resyncs", ev)
	}
	snap, ok := nextEvent(t, out, &logs).(mixer.AudioSnapshot)
	if !ok || snap.DefaultOutput != "sink-2" || len(snap.Devices) != 1 {
		t.Fatalf("event 4 = %#v, want the full snapshot of the new connection", snap)
	}
	if snap.Resync != nil {
		t.Errorf("snapshot after the reconnect has Resync = %+v, want nil as after any loss", snap.Resync)
	}
	b.wire.Lock()
	if !b.stallAt.IsZero() || b.missed != nil {
		t.Errorf("stall state leaked into the new connection: stallAt=%v missed=%v", b.stallAt, b.missed)
	}
	b.wire.Unlock()
	if err := b.Apply(mixer.SetDeviceMute{Device: "mic", Muted: true}); err != nil {
		t.Errorf("Apply after the reconnect = %v, want nil", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}

	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if len(out) != 0 {
		t.Errorf("unexpected extra event %#v", <-out)
	}
	wantWaits := []time.Duration{
		500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, // resyncs
		500 * time.Millisecond, // reconnect
	}
	if got := clock.recordedWaits(); !slices.Equal(got, wantWaits) {
		t.Errorf("waits = %v, want %v", got, wantWaits)
	}
	if errs, debugs := countLogs(logs.String(), logattr.ErrAudioLost); errs != 1 || debugs != 0 {
		t.Errorf("audio_connection_lost logs: ERROR=%d DEBUG=%d, want 1 and 0\nlogs:\n%s", errs, debugs, logs.String())
	}
}

// Three unanswered resyncs in a row keep the connection, also again and again:
// a good resync and a refusal both show that the server answers, so each
// starts the count again (SVC-04, #339).
func TestSVC04_AnsweringServerKeepsSessionDespiteTimeouts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		between   peerStep
		snapshots int
	}{
		{"good resync resets the count", answer, 2},
		{"refusal resets the count", refuse, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, server := listenFakePulse(t, "tcp")
			var logs syncBuf
			b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
			newPulseClock().install(b)

			keepOpen := make(chan struct{})
			peerDone := make(chan error, 1)
			go func() {
				peer, err := acceptFakePulse(ln)
				if err != nil {
					peerDone <- err
					return
				}
				defer func() { _ = peer.close() }()
				peerDone <- peer.serveResyncs(stayQuiet, stayQuiet, stayQuiet, tc.between,
					stayQuiet, stayQuiet, stayQuiet, answer)
				<-keepOpen
			}()
			defer close(keepOpen)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := make(chan mixer.Event, 16)
			runDone := make(chan error, 1)
			go func() { runDone <- b.runWith(ctx, out, dialQuick, b.session) }()

			if ev := nextEvent(t, out, &logs); ev != (mixer.AudioLost{}) {
				t.Fatalf("event 1 = %#v, want AudioLost at startup", ev)
			}
			for i := range 1 + tc.snapshots {
				if ev := nextEvent(t, out, &logs); !isAudioSnapshot(ev) {
					t.Fatalf("event %d = %#v, want AudioSnapshot on the same connection; logs:\n%s", i+2, ev, logs.String())
				}
			}
			if err := <-peerDone; err != nil {
				t.Fatalf("peer: %v", err)
			}
			cancel()
			if err := <-runDone; !errors.Is(err, context.Canceled) {
				t.Fatalf("runWith = %v, want context.Canceled", err)
			}
		})
	}
}

// The silence itself is not a stable session: a server that answers only right
// after each connect gets growing reconnect waits and one ERROR, although four
// unanswered resyncs take longer than stableAfter. A session that was stable
// before the silence logs ERROR and starts from the shortest wait (SVC-04).
func TestSVC04_SilenceDoesNotCountAsStableSession(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	clock := newPulseClock()
	clock.install(b)

	const sessions = 3
	peerDone := make(chan error, 1)
	go func() {
		peerDone <- func() error {
			for range sessions {
				peer, err := acceptFakePulse(ln)
				if err != nil {
					return err
				}
				err = peer.serveResyncs(stayQuiet, stayQuiet, stayQuiet, stayQuiet)
				if err == nil {
					err = peer.expectClosed()
				}
				_ = peer.close()
				if err != nil {
					return err
				}
			}
			return nil
		}()
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dials := 0
	err := b.runWith(ctx, make(chan mixer.Event, 16), func(ctx context.Context, srv string) (*conn, error) {
		if dials++; dials > sessions {
			cancel()
			return nil, ctx.Err()
		}
		return dialQuick(ctx, srv)
	}, func(ctx context.Context, k *conn, out chan<- mixer.Event, onReady func()) error {
		return b.session(ctx, k, out, func() {
			onReady()
			if dials == sessions {
				clock.advance(b.stableAfter) // the last session is stable first
			}
		})
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runWith = %v, want context.Canceled", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}

	var reconnects []time.Duration
	for i, d := range clock.recordedWaits() {
		if i%(silentResyncs+1) == silentResyncs {
			reconnects = append(reconnects, d)
		}
	}
	want := []time.Duration{500 * time.Millisecond, time.Second, 500 * time.Millisecond}
	if !slices.Equal(reconnects, want) {
		t.Errorf("reconnect waits = %v, want %v (all waits %v)", reconnects, want, clock.recordedWaits())
	}
	if errs, debugs := countLogs(logs.String(), logattr.ErrAudioLost); errs != 2 || debugs != 1 {
		t.Errorf("audio_connection_lost logs: ERROR=%d DEBUG=%d, want 2 and 1\nlogs:\n%s", errs, debugs, logs.String())
	}
}

// Stopping Apptrol during the last attempt ends Run at once, without waiting
// for that attempt's timeout and without reporting a loss (SVC-04, SVC-05).
func TestSVC04_ShutdownDuringLastSilentResync(t *testing.T) {
	ln, server := listenFakePulse(t, "tcp")
	var logs syncBuf
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	clock := newPulseClock()
	clock.install(b)
	var cur *conn
	b.after = func(d time.Duration) <-chan time.Time {
		ch := clock.after(d)
		if len(clock.recordedWaits()) == silentResyncs {
			cur.setTimeout(time.Minute) // only the cancel can end the last attempt
		}
		return ch
	}

	lastAttempt := make(chan error, 1)
	keepOpen := make(chan struct{})
	defer close(keepOpen)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			lastAttempt <- err
			return
		}
		defer func() { _ = peer.close() }()
		lastAttempt <- peer.serveResyncs(stayQuiet, stayQuiet, stayQuiet, stayQuiet)
		<-keepOpen
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := make(chan mixer.Event, 16)
	runDone := make(chan error, 1)
	go func() {
		runDone <- b.runWith(ctx, out, func(ctx context.Context, srv string) (*conn, error) {
			k, err := dialQuick(ctx, srv)
			cur = k
			return k, err
		}, b.session)
	}()

	if err := <-lastAttempt; err != nil {
		t.Fatalf("peer: %v\nlogs:\n%s", err, logs.String())
	}
	cancel()
	select {
	case err := <-runDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("runWith = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runWith did not return after the cancel")
	}
	if len(out) != 2 { // AudioLost at startup and the first snapshot
		t.Errorf("%d events, want 2 (no AudioLost for a shutdown)", len(out))
	}
	if strings.Contains(logs.String(), logattr.ErrAudioLost) {
		t.Errorf("a shutdown was logged as a lost connection:\n%s", logs.String())
	}
}
