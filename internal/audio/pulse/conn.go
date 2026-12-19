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
	"net"
	"os"
	"path/filepath"
	"slices"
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
// authentication and client-name handshake (SVC-04, CFG-10, ADR 0003, #338).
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
	c     *proto.Client
	close func() error

	events   chan proto.SubscribeEvent
	overflow atomic.Bool // events were dropped; a full re-read is needed

	closed    chan struct{} // closed when the connection is lost or closed
	closeOnce sync.Once
}

// pulseEndpoint is one parsed PulseAudio server address.
type pulseEndpoint struct {
	network string
	addr    string
}

// dial connects to the server with a bounded deadline that also honors ctx
// cancellation for both the socket dial and the authentication/setup handshake
// (SVC-04, CFG-10, ADR 0003, #338). An empty server means the default: the
// PULSE_SERVER variable, or the socket in $XDG_RUNTIME_DIR/pulse/.
func dial(ctx context.Context, server string) (*conn, error) {
	return dialWith(ctx, server, dialTimeout, nil)
}

func dialWith(ctx context.Context, server string, timeout time.Duration,
	dialContext func(context.Context, string, string) (net.Conn, error)) (*conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("connecting to the audio server: %w", err)
	}
	endpoints, err := resolveEndpoints(server)
	if err != nil {
		return nil, fmt.Errorf("connecting to the audio server: %w", err)
	}
	if dialContext == nil {
		dialContext = (&net.Dialer{}).DialContext
	}
	cookie := loadPulseCookie()

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastErr error
	for _, ep := range endpoints {
		k, err := dialEndpoint(dialCtx, dialContext, ep, cookie)
		if err == nil {
			return k, nil
		}
		// Netpoll can report os.ErrDeadlineExceeded from nc.SetDeadline
		// slightly before context.WithTimeout flips dialCtx.Err().
		if dialCtx.Err() != nil || errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, fmt.Errorf("connecting to the audio server: %w", dialContextErr(ctx, dialCtx))
		}
		lastErr = err
	}
	return nil, fmt.Errorf("connecting to the audio server: %w", lastErr)
}

func dialContextErr(parent, dialCtx context.Context) error {
	if err := parent.Err(); err != nil {
		return err
	}
	if err := dialCtx.Err(); err != nil {
		return err
	}
	return context.DeadlineExceeded
}

func dialEndpoint(dialCtx context.Context, dialContext func(context.Context, string, string) (net.Conn, error),
	ep pulseEndpoint, cookie []byte) (*conn, error) {
	nc, err := dialContext(dialCtx, ep.network, ep.addr)
	if err != nil {
		return nil, err
	}
	if deadline, ok := dialCtx.Deadline(); ok {
		if err := nc.SetDeadline(deadline); err != nil {
			_ = nc.Close()
			return nil, err
		}
	}
	// Closing the raw socket interrupts any blocked read or write inside Auth
	// or SetClientName as soon as dialCtx is canceled or expires (SVC-04,
	// CFG-10, ADR 0003, #338).
	stop := context.AfterFunc(dialCtx, func() { _ = nc.Close() })

	c := &proto.Client{}
	k := &conn{
		c:      c,
		close:  nc.Close,
		events: make(chan proto.SubscribeEvent, eventBuffer),
		closed: make(chan struct{}),
	}
	// Set Callback before Open so ConnectionClosed on the library's read
	// goroutine is never missed and never races with Open. The callback must
	// never block or make requests itself, so it only queues events.
	c.Callback = k.callback
	c.Open(nc)
	c.SetTimeout(requestTimeout)

	var authReply proto.AuthReply
	if err := k.request(&proto.Auth{Version: c.Version(), Cookie: cookie}, &authReply); err != nil {
		stop()
		k.shutdown()
		return nil, err
	}
	c.SetVersion(c.Version().Min(authReply.Version))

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
	if !stop() || dialCtx.Err() != nil {
		k.shutdown()
		return nil, dialCtx.Err()
	}
	select {
	case <-k.closed:
		k.shutdown()
		return nil, errors.New("connection closed during setup")
	default:
	}
	return k, nil
}

// resolveEndpoints turns server (or PULSE_SERVER, or the local runtime socket)
// into dialable endpoints in PulseAudio server-string order (SVC-04, CFG-10,
// ADR 0003, #338).
func resolveEndpoints(server string) ([]pulseEndpoint, error) {
	if server == "" {
		server = os.Getenv("PULSE_SERVER")
	}
	if server == "" {
		return defaultEndpoints(), nil
	}
	return parseServerString(server, localHostIDs())
}

func defaultEndpoints() []pulseEndpoint {
	if dir := os.Getenv("PULSE_RUNTIME_PATH"); dir != "" {
		return []pulseEndpoint{{network: "unix", addr: filepath.Join(dir, "native")}}
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return []pulseEndpoint{{network: "unix", addr: filepath.Join(dir, "pulse", "native")}}
	}
	return []pulseEndpoint{
		{network: "unix", addr: fmt.Sprintf("/run/user/%d/pulse/native", os.Getuid())},
		{network: "unix", addr: "/var/run/pulse/native"},
	}
}

func parseServerString(server string, hostIDs []string) ([]pulseEndpoint, error) {
	var endpoints []pulseEndpoint
	var lastErr error
	for _, raw := range strings.Fields(server) {
		rest := raw
		if strings.HasPrefix(rest, "{") {
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				lastErr = fmt.Errorf("invalid PulseAudio server %q: missing '}'", raw)
				continue
			}
			if !slices.Contains(hostIDs, rest[1:end]) {
				continue
			}
			rest = rest[end+1:]
		}
		ep, err := parseServerEntry(rest)
		if err != nil {
			lastErr = err
			continue
		}
		endpoints = append(endpoints, ep)
	}
	if len(endpoints) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("no valid PulseAudio server")
	}
	return endpoints, nil
}

func parseServerEntry(entry string) (pulseEndpoint, error) {
	if entry == "" {
		return pulseEndpoint{}, errors.New("empty PulseAudio server address")
	}
	if path, ok := strings.CutPrefix(entry, "unix:"); ok {
		if path == "" {
			return pulseEndpoint{}, errors.New("empty PulseAudio unix socket path")
		}
		if !filepath.IsAbs(path) && !strings.HasPrefix(path, "@") {
			if dir := os.Getenv("PULSE_RUNTIME_PATH"); dir != "" {
				path = filepath.Join(dir, path)
			} else if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
				path = filepath.Join(dir, "pulse", path)
			}
		}
		return pulseEndpoint{network: "unix", addr: path}, nil
	}
	if strings.HasPrefix(entry, "/") {
		return pulseEndpoint{network: "unix", addr: entry}, nil
	}
	network, target := "tcp", entry
	switch {
	case strings.HasPrefix(entry, "tcp4:"):
		network, target = "tcp4", strings.TrimPrefix(entry, "tcp4:")
	case strings.HasPrefix(entry, "tcp6:"):
		network, target = "tcp6", strings.TrimPrefix(entry, "tcp6:")
	case strings.HasPrefix(entry, "tcp:"):
		network, target = "tcp", strings.TrimPrefix(entry, "tcp:")
	}
	addr, err := withDefaultPort(target, defaultPulsePort)
	if err != nil {
		return pulseEndpoint{}, err
	}
	return pulseEndpoint{network: network, addr: addr}, nil
}

func withDefaultPort(target, defaultPort string) (string, error) {
	if target == "" {
		return "", errors.New("empty PulseAudio server host")
	}
	if host, port, err := net.SplitHostPort(target); err == nil {
		if host == "" {
			return "", fmt.Errorf("PulseAudio server %q has no host", target)
		}
		if port == "" {
			return net.JoinHostPort(host, defaultPort), nil
		}
		return target, nil
	}
	if strings.HasPrefix(target, "[") && strings.HasSuffix(target, "]") {
		inner := target[1 : len(target)-1]
		if inner == "" {
			return "", fmt.Errorf("PulseAudio server %q has no host", target)
		}
		return net.JoinHostPort(inner, defaultPort), nil
	}
	if !strings.Contains(target, ":") || net.ParseIP(target) != nil {
		return net.JoinHostPort(target, defaultPort), nil
	}
	return "", fmt.Errorf("invalid PulseAudio server address %q", target)
}

func localHostIDs() []string {
	var ids []string
	if host, err := os.Hostname(); err == nil && host != "" {
		ids = append(ids, host)
	}
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if data, err := os.ReadFile(path); err == nil {
			if id := strings.TrimSpace(string(data)); id != "" {
				ids = append(ids, id)
				break
			}
		}
	}
	return ids
}

func loadPulseCookie() []byte {
	if path := os.Getenv("PULSE_COOKIE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			return data
		}
		return make([]byte, pulseCookieSize)
	}
	var candidates []string
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "pulse", "cookie"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".config", "pulse", "cookie"),
			filepath.Join(home, ".pulse-cookie"),
		)
	}
	for _, path := range candidates {
		if data, err := os.ReadFile(path); err == nil {
			return data
		}
	}
	return make([]byte, pulseCookieSize)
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

// request sends one request. An error that is not an answer from the server
// (a broken socket, a timeout) marks the connection as lost.
func (k *conn) request(req proto.RequestArgs, rpl proto.Reply) error {
	err := k.c.Request(req, rpl)
	if err != nil && !isServerError(err) {
		k.lost()
	}
	return err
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
	return &r, k.request(&proto.GetServerInfo{}, &r)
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
