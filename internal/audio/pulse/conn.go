// Package pulse connects Apptrol to the audio server through the PulseAudio
// protocol. PipeWire serves this protocol through pipewire-pulse (ADR 0003),
// and plain PulseAudio speaks it natively (NFR-01).
//
// The package tracks playback streams ("sink inputs"), capture devices
// ("sources") and output devices ("sinks"), turns changes into mixer events,
// and carries out the mixer's volume and mute actions. Backend reconnects on
// its own when the server restarts (SVC-04). List reads everything once for
// `apptrol list` (CFG-10, OUT-12).
package pulse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/version"
)

// requestTimeout bounds every request to the server.
const requestTimeout = 2 * time.Second

// dialTimeout bounds opening the socket and completing the PulseAudio
// authentication and client-name handshake for each candidate server (SVC-04,
// CFG-10, ADR 0003, ADR 0055, #338).
const dialTimeout = 5 * time.Second

const (
	defaultPulsePort = "4713"
	pulseCookieSize  = 256
)

// eventBuffer is how many change notifications may queue up before the
// backend stops tracking single changes and reads everything again.
const eventBuffer = 1024

// conn is one connection to the audio server.
type conn struct {
	c       *proto.Client
	close   func() error
	tracked *trackingRW

	events        chan proto.SubscribeEvent
	overflow      atomic.Bool   // events were dropped; a full re-read is needed
	resyncReq     chan struct{} // buffered 1; signals session to resync after a timed-out Apply
	resyncPending atomic.Bool   // resync is pending; Apply fails fast with ErrNotConnected

	closed    chan struct{} // closed when the connection is lost or closed
	closeOnce sync.Once
}

// pulseEndpoint is one parsed PulseAudio server address.
type pulseEndpoint struct {
	network string
	addr    string
}

func (ep pulseEndpoint) String() string {
	return ep.network + ":" + ep.addr
}

// dialErrors joins per-candidate connection errors on one line while
// preserving errors.Is and errors.As across every tried candidate.
type dialErrors []error

func (e dialErrors) Error() string {
	parts := make([]string, len(e))
	for i, err := range e {
		parts[i] = err.Error()
	}
	return strings.Join(parts, "; ")
}

func (e dialErrors) Unwrap() []error { return e }

// trackingRW wraps the socket passed to proto.Client so that:
//   - any read error (not just io.EOF, the only error proto.Client reports via
//     ConnectionClosed) is recorded and marks the connection lost;
//   - once setup finishes (writeTimeout > 0), every write is bounded by
//     writeTimeout so a server that stops reading cannot block Write forever
//     while holding Backend.wire (SVC-04, SVC-05, #339);
//   - any write error, including a partial write or write timeout, is recorded
//     and shuts down the socket because proto.Client.Send ignores write errors
//     (SVC-04, CFG-10, ADR 0003, #338, #339).
type trackingRW struct {
	conn         net.Conn
	writeMu      sync.Mutex
	writeTimeout atomic.Int64 // nanoseconds; 0 during dialEndpoint (which sets nc.SetDeadline)
	readErr      atomic.Pointer[error]
	writeErr     atomic.Pointer[error]
	onReadErr    func()
	onWriteErr   func()
}

func (r *trackingRW) setWriteTimeout(d time.Duration) {
	r.writeTimeout.Store(int64(d))
}

func (r *trackingRW) Read(p []byte) (int, error) {
	n, err := r.conn.Read(p)
	if err != nil {
		e := err
		if r.readErr.CompareAndSwap(nil, &e) && r.onReadErr != nil {
			r.onReadErr()
		}
	}
	return n, err
}

func (r *trackingRW) Write(p []byte) (int, error) {
	r.writeMu.Lock()
	d := time.Duration(r.writeTimeout.Load())
	if d > 0 {
		if err := r.conn.SetWriteDeadline(time.Now().Add(d)); err != nil {
			r.writeMu.Unlock()
			r.recordWriteErr(err)
			return 0, err
		}
	}
	n, err := r.conn.Write(p)
	if d > 0 {
		_ = r.conn.SetWriteDeadline(time.Time{})
	}
	r.writeMu.Unlock()
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		r.recordWriteErr(err)
	}
	return n, err
}

func (r *trackingRW) recordWriteErr(err error) {
	e := err
	if r.writeErr.CompareAndSwap(nil, &e) && r.onWriteErr != nil {
		r.onWriteErr()
	}
}

func (r *trackingRW) ioError() error {
	if p := r.writeErr.Load(); p != nil {
		return *p
	}
	if p := r.readErr.Load(); p != nil {
		return *p
	}
	return nil
}

// dial connects to the server, giving each candidate its own dialTimeout bound
// for the socket dial and authentication/setup handshake while honoring ctx
// cancellation across the whole attempt (SVC-04, CFG-10, ADR 0003, ADR 0055,
// #338). An empty server means the default: the PULSE_SERVER variable, or the
// socket in $XDG_RUNTIME_DIR/pulse/.
func dial(ctx context.Context, server string) (*conn, error) {
	return dialWith(ctx, server, dialTimeout, nil)
}

func dialWith(ctx context.Context, server string, timeout time.Duration,
	dialContext func(context.Context, string, string) (net.Conn, error)) (*conn, error) {
	if err := callerExpired(ctx); err != nil {
		return nil, fmt.Errorf("connecting to the audio server: %w", err)
	}
	endpoints, err := resolveEndpoints(server)
	if err != nil {
		return nil, fmt.Errorf("connecting to the audio server: %w", err)
	}
	if dialContext == nil {
		dialContext = (&net.Dialer{}).DialContext
	}

	var errs []error
	for _, ep := range endpoints {
		if err := callerExpired(ctx); err != nil {
			errs = append(errs, err)
			return nil, fmt.Errorf("connecting to the audio server: %w", dialErrors(errs))
		}
		k, err := dialCandidate(ctx, timeout, dialContext, ep)
		if err == nil {
			return k, nil
		}
		if cErr := callerExpired(ctx); cErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ep, cErr))
			return nil, fmt.Errorf("connecting to the audio server: %w", dialErrors(errs))
		}
		errs = append(errs, fmt.Errorf("%s: %w", ep, err))
	}
	return nil, fmt.Errorf("connecting to the audio server: %w", dialErrors(errs))
}

func callerExpired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func dialCandidate(ctx context.Context, timeout time.Duration,
	dialContext func(context.Context, string, string) (net.Conn, error), ep pulseEndpoint) (*conn, error) {
	epCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, hasDeadline := epCtx.Deadline()

	k, err := dialEndpoint(epCtx, dialContext, ep)
	if err == nil {
		return k, nil
	}
	if cErr := callerExpired(ctx); cErr != nil {
		return nil, cErr
	}
	// Netpoll can report os.ErrDeadlineExceeded from nc.SetDeadline slightly
	// before context.WithTimeout flips epCtx.Err(), and AfterFunc can close
	// the socket with net.ErrClosed once epCtx expires.
	if epCtx.Err() != nil || (hasDeadline && !time.Now().Before(deadline)) || errors.Is(err, os.ErrDeadlineExceeded) {
		return nil, context.DeadlineExceeded
	}
	return nil, err
}

func dialEndpoint(dialCtx context.Context, dialContext func(context.Context, string, string) (net.Conn, error),
	ep pulseEndpoint) (*conn, error) {
	nc, err := dialContext(dialCtx, ep.network, ep.addr)
	if err != nil {
		if nc != nil {
			_ = nc.Close()
		}
		return nil, err
	}
	if err := dialCtx.Err(); err != nil {
		_ = nc.Close()
		return nil, err
	}
	deadline, hasDeadline := dialCtx.Deadline()
	if hasDeadline {
		if !time.Now().Before(deadline) {
			_ = nc.Close()
			return nil, context.DeadlineExceeded
		}
		if err := nc.SetDeadline(deadline); err != nil {
			_ = nc.Close()
			return nil, err
		}
	}
	cookie, err := loadPulseCookie()
	if err != nil {
		_ = nc.Close()
		return nil, err
	}

	// Closing the raw socket interrupts any blocked read or write inside Auth
	// or SetClientName as soon as dialCtx is canceled or expires (SVC-04,
	// CFG-10, ADR 0003, #338).
	stop := context.AfterFunc(dialCtx, func() { _ = nc.Close() })

	c := &proto.Client{}
	k := &conn{
		c:         c,
		close:     nc.Close,
		events:    make(chan proto.SubscribeEvent, eventBuffer),
		resyncReq: make(chan struct{}, 1),
		closed:    make(chan struct{}),
	}
	tracked := &trackingRW{conn: nc, onReadErr: k.lost, onWriteErr: k.shutdown}
	k.tracked = tracked
	// Set Callback before Open so ConnectionClosed on the library's read
	// goroutine is never missed and never races with Open. The callback must
	// never block or make requests itself, so it only queues events.
	c.Callback = k.callback
	c.Open(tracked)
	c.SetTimeout(requestTimeout)

	var authReply proto.AuthReply
	if err := k.request(&proto.Auth{Version: c.Version(), Cookie: cookie}, &authReply); err != nil {
		stop()
		k.shutdown()
		return nil, err
	}
	c.SetVersion(authReply.Version)

	ver, _, _ := version.Info()
	props := proto.PropList{
		"application.name":           proto.PropListString("Apptrol"),
		"application.id":             proto.PropListString("io.github.dzobash.apptrol"),
		"application.version":        proto.PropListString(ver),
		"application.icon_name":      proto.PropListString("apptrol"),
		"application.process.id":     proto.PropListString(fmt.Sprint(os.Getpid())),
		"application.process.binary": proto.PropListString("apptrol"),
	}
	if err := k.request(&proto.SetClientName{Props: props}, &proto.SetClientNameReply{}); err != nil {
		stop()
		k.shutdown()
		return nil, err
	}

	// Clear the setup deadline before deregistering the cancellation hook so
	// the live connection outlives dialCtx (SVC-04, CFG-10, ADR 0003, #338).
	if err := nc.SetDeadline(time.Time{}); err != nil {
		stop()
		k.shutdown()
		return nil, err
	}
	if !stop() {
		k.shutdown()
		if err := dialCtx.Err(); err != nil {
			return nil, err
		}
		return nil, context.DeadlineExceeded
	}
	if err := dialCtx.Err(); err != nil {
		k.shutdown()
		return nil, err
	}
	if hasDeadline && !time.Now().Before(deadline) {
		k.shutdown()
		return nil, context.DeadlineExceeded
	}
	if err := tracked.ioError(); err != nil {
		k.shutdown()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	select {
	case <-k.closed:
		k.shutdown()
		return nil, errors.New("connection closed during setup")
	default:
	}
	// Now that the setup deadline is cleared, bound every subsequent socket
	// write to requestTimeout so a server that stops reading cannot block
	// Backend.wire forever (SVC-04, SVC-05, #339).
	tracked.setWriteTimeout(requestTimeout)
	return k, nil
}

// resolveEndpoints turns server (or PULSE_SERVER, or the default runtime
// socket) into dialable endpoints matching upstream jfreymuth/pulse/proto
// v0.1.3, with clean errors instead of upstream's unclosed-'{' panic and
// empty-filter (nil, nil, nil) bugs (SVC-04, CFG-10, ADR 0003, #338).
func resolveEndpoints(server string) ([]pulseEndpoint, error) {
	var raw string
	switch {
	case server != "":
		raw = server
	default:
		env, ok := os.LookupEnv("PULSE_SERVER")
		if !ok {
			eps := defaultEndpoints()
			if len(eps) == 0 {
				return nil, errors.New("no valid PulseAudio server")
			}
			return eps, nil
		}
		raw = env
	}
	if len(strings.Fields(raw)) == 0 {
		return nil, errors.New("no valid PulseAudio server")
	}
	localname, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	return parseServerString(raw, localname)
}

func defaultEndpoints() []pulseEndpoint {
	switch runtime.GOOS {
	case "dragonfly", "freebsd", "linux", "netbsd", "openbsd":
		return []pulseEndpoint{{
			network: "unix",
			addr:    path.Join(os.Getenv("XDG_RUNTIME_DIR"), "pulse/native"),
		}}
	case "darwin":
		u, err := user.Current()
		if err != nil {
			return nil
		}
		h, err := os.Hostname()
		if err != nil {
			return nil
		}
		return []pulseEndpoint{{
			network: "unix",
			addr:    fmt.Sprintf("%s/.config/pulse/%s-runtime/native", u.HomeDir, h),
		}}
	}
	return nil
}

func parseServerString(str, localname string) ([]pulseEndpoint, error) {
	var endpoints []pulseEndpoint
	for _, raw := range strings.Fields(str) {
		s := raw
		var hostFilter string
		if s[0] == '{' {
			end := strings.IndexByte(s, '}')
			if end < 0 {
				return nil, fmt.Errorf("invalid PulseAudio server %q: missing '}'", raw)
			}
			hostFilter = s[1:end]
			s = s[end+1:]
		}
		if len(s) == 0 {
			continue
		}
		if hostFilter != "" && localname != hostFilter {
			continue
		}
		endpoints = append(endpoints, parseServerEntry(s))
	}
	if len(endpoints) == 0 {
		return nil, errors.New("no valid PulseAudio server")
	}
	return endpoints, nil
}

func parseServerEntry(s string) pulseEndpoint {
	switch {
	case s[0] == '/':
		return pulseEndpoint{network: "unix", addr: s}
	case strings.HasPrefix(s, "unix:"):
		return pulseEndpoint{network: "unix", addr: s[5:]}
	case strings.HasPrefix(s, "tcp6:"):
		return pulseEndpoint{network: "tcp6", addr: s[5:]}
	case strings.HasPrefix(s, "tcp4:"):
		return pulseEndpoint{network: "tcp4", addr: s[5:]}
	case strings.HasPrefix(s, "tcp:"):
		return pulseEndpoint{network: "tcp", addr: s[4:]}
	default:
		if _, _, err := net.SplitHostPort(s); err == nil {
			return pulseEndpoint{network: "tcp", addr: s}
		}
		return pulseEndpoint{network: "tcp", addr: net.JoinHostPort(s, defaultPulsePort)}
	}
}

func loadPulseCookie() ([]byte, error) {
	cookiePath := os.Getenv("HOME") + "/.config/pulse/cookie"
	if p, ok := os.LookupEnv("PULSE_COOKIE"); ok {
		cookiePath = p
	}
	cookie, err := os.ReadFile(cookiePath)
	if err != nil {
		if os.IsNotExist(err) {
			// If the server is launched with auth-anonymous=1,
			// any 256 bytes cookie will be accepted.
			return make([]byte, pulseCookieSize), nil
		}
		return nil, err
	}
	return cookie, nil
}

func (k *conn) callback(msg interface{}) {
	switch msg := msg.(type) {
	case *proto.SubscribeEvent:
		select {
		case k.events <- *msg:
		default:
			k.overflow.Store(true)
		}
	case *proto.ConnectionClosed:
		k.lost()
	}
}

// request sends one request. Only real socket or connection errors mark the
// connection as lost; server errors and per-request timeouts fail only this
// request while the underlying reader and writer stay healthy (SVC-04,
// ADR 0003, #339).
func (k *conn) request(req proto.RequestArgs, rpl proto.Reply) error {
	err := k.c.Request(req, rpl)
	if wErr := k.writeError(); wErr != nil {
		k.shutdown()
		if err == nil || isRequestTimeout(err) || errors.Is(err, net.ErrClosed) {
			return wErr
		}
		return err
	}
	if err != nil && !k.isPerRequestError(err) {
		k.lost()
	}
	return err
}

func (k *conn) setTimeout(d time.Duration) {
	k.c.SetTimeout(d)
	if k.tracked != nil {
		k.tracked.setWriteTimeout(d)
	}
}

func (k *conn) requestResync() {
	k.resyncPending.Store(true)
	if k.resyncReq == nil {
		return
	}
	select {
	case k.resyncReq <- struct{}{}:
	default:
	}
}

func (k *conn) lost() { k.closeOnce.Do(func() { close(k.closed) }) }

func (k *conn) shutdown() {
	_ = k.close()
	k.lost()
}

// isServerError reports whether err is an error code sent by the server, as
// opposed to a failure of the connection itself.
func isServerError(err error) bool {
	var pe proto.Error
	return errors.As(err, &pe)
}

// isRequestTimeout reports whether err is proto.Client's per-request timeout
// (requestTimeout) rather than a socket error (SVC-04, ADR 0003, #339).
func isRequestTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

func (k *conn) writeError() error {
	if k.tracked == nil {
		return nil
	}
	if p := k.tracked.writeErr.Load(); p != nil {
		return *p
	}
	return nil
}

func (k *conn) hasIOError() bool {
	return k.tracked != nil && k.tracked.ioError() != nil
}

// isPerRequestError reports whether err failed only this request while leaving
// the connection usable (SVC-04, ADR 0003, #339).
func (k *conn) isPerRequestError(err error) bool {
	if k.hasIOError() {
		return false
	}
	select {
	case <-k.closed:
		return false
	default:
	}
	return isServerError(err) || isRequestTimeout(err) || errors.Is(err, errOutputLayout)
}

// IsGone reports whether err means the stream or device no longer exists. It
// happens when an app stops just as its volume is set, and is harmless.
func IsGone(err error) bool { return errors.Is(err, proto.ErrNoSuchEntity) }

func (k *conn) subscribe() error {
	// Sinks are output devices (OUT-12, ADR 0027); the server's own changes
	// include a new default output (OUT-03, ADR 0038).
	return k.request(&proto.Subscribe{Mask: proto.SubscriptionMaskSinkInput | proto.SubscriptionMaskSource |
		proto.SubscriptionMaskSink | proto.SubscriptionMaskServer}, nil)
}

func (k *conn) serverInfo() (*proto.GetServerInfoReply, error) {
	var r proto.GetServerInfoReply
	if err := k.request(&proto.GetServerInfo{}, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (k *conn) streams() ([]StreamInfo, error) {
	var r proto.GetSinkInputInfoListReply
	if err := k.request(&proto.GetSinkInputInfoList{}, &r); err != nil {
		return nil, err
	}
	out := make([]StreamInfo, 0, len(r))
	for _, s := range r {
		out = append(out, streamFromReply(s))
	}
	return out, nil
}

func (k *conn) stream(index uint32) (StreamInfo, error) {
	var r proto.GetSinkInputInfoReply
	if err := k.request(&proto.GetSinkInputInfo{SinkInputIndex: index}, &r); err != nil {
		return StreamInfo{}, err
	}
	return streamFromReply(&r), nil
}

// sources returns the capture devices, without monitors of outputs.
func (k *conn) sources() ([]SourceInfo, error) {
	var r proto.GetSourceInfoListReply
	if err := k.request(&proto.GetSourceInfoList{}, &r); err != nil {
		return nil, err
	}
	out := make([]SourceInfo, 0, len(r))
	for _, s := range r {
		if info, ok := sourceFromReply(s); ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// source returns one capture device; ok is false for a monitor.
func (k *conn) source(index uint32) (info SourceInfo, ok bool, err error) {
	var r proto.GetSourceInfoReply
	if err := k.request(&proto.GetSourceInfo{SourceIndex: index}, &r); err != nil {
		return SourceInfo{}, false, err
	}
	info, ok = sourceFromReply(&r)
	return info, ok, nil
}

func (k *conn) sourceByName(name string) (info SourceInfo, ok bool, err error) {
	var r proto.GetSourceInfoReply
	if err := k.request(&proto.GetSourceInfo{SourceIndex: proto.Undefined, SourceName: name}, &r); err != nil {
		return SourceInfo{}, false, err
	}
	info, ok = sourceFromReply(&r)
	return info, ok, nil
}

// sinks returns the output devices (OUT-12, ADR 0027).
func (k *conn) sinks() ([]SinkInfo, error) {
	var r proto.GetSinkInfoListReply
	if err := k.request(&proto.GetSinkInfoList{}, &r); err != nil {
		return nil, err
	}
	out := make([]SinkInfo, 0, len(r))
	for _, s := range r {
		out = append(out, sinkFromReply(s))
	}
	return out, nil
}

// sink returns one output device, for a change notification (OUT-12, ADR 0027).
func (k *conn) sink(index uint32) (SinkInfo, error) {
	var r proto.GetSinkInfoReply
	if err := k.request(&proto.GetSinkInfo{SinkIndex: index}, &r); err != nil {
		return SinkInfo{}, err
	}
	return sinkFromReply(&r), nil
}

func (k *conn) setStreamVolume(index uint32, channels int, v float64) error {
	return k.request(&proto.SetSinkInputVolume{SinkInputIndex: index, ChannelVolumes: channelVolumes(channels, v)}, nil)
}

func (k *conn) setStreamMute(index uint32, muted bool) error {
	return k.request(&proto.SetSinkInputMute{SinkInputIndex: index, Mute: muted}, nil)
}

func (k *conn) setSourceVolume(name string, channels int, v float64) error {
	return k.request(&proto.SetSourceVolume{SourceIndex: proto.Undefined, SourceName: name,
		ChannelVolumes: channelVolumes(channels, v)}, nil)
}

func (k *conn) setSourceMute(name string, muted bool) error {
	return k.request(&proto.SetSourceMute{SourceIndex: proto.Undefined, SourceName: name, Mute: muted}, nil)
}

// sinkByName returns one output device by its unique name, for its channel
// count when Apptrol sets its volume (OUT-01, ADR 0027).
func (k *conn) sinkByName(name string) (SinkInfo, error) {
	var r proto.GetSinkInfoReply
	if err := k.request(&proto.GetSinkInfo{SinkIndex: proto.Undefined, SinkName: name}, &r); err != nil {
		return SinkInfo{}, err
	}
	return sinkFromReply(&r), nil
}

// setSinkVolume sends the adapter's balanced channel vector unchanged
// (OUT-14, OUT-16, ADR 0039).
func (k *conn) setSinkVolume(name string, volumes proto.ChannelVolumes) error {
	return k.request(&proto.SetSinkVolume{SinkIndex: proto.Undefined, SinkName: name,
		ChannelVolumes: volumes}, nil)
}

// setSinkMute sets the output mute through PulseAudio (OUT-06, ADR 0027).
func (k *conn) setSinkMute(name string, muted bool) error {
	return k.request(&proto.SetSinkMute{SinkIndex: proto.Undefined, SinkName: name, Mute: muted}, nil)
}

// Snapshot converts listed streams, sources and sinks, and both default names,
// into the mixer's event (SVC-04; sinks: OUT-12, ADR 0027; defaults: INPUT-09,
// OUT-03, ADR 0038).
func Snapshot(streams []StreamInfo, sources []SourceInfo, sinks []SinkInfo, defaultSink, defaultSource string) mixer.AudioSnapshot {
	ev := mixer.AudioSnapshot{Streams: make([]mixer.Stream, 0, len(streams)), Devices: make([]mixer.Device, 0, len(sources)),
		Outputs: make([]mixer.Device, 0, len(sinks)), DefaultOutput: defaultSink, DefaultInput: defaultSource}
	for _, s := range streams {
		ev.Streams = append(ev.Streams, s.Stream)
	}
	for _, d := range sources {
		ev.Devices = append(ev.Devices, d.Device)
	}
	for _, d := range sinks {
		ev.Outputs = append(ev.Outputs, d.Device)
	}
	return ev
}
