package pulse

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// ErrNotConnected is returned by Apply while there is no connection to the
// audio server. The service re-applies everything after reconnecting (SVC-04).
var ErrNotConnected = errors.New("not connected to the audio server")

// errLost ends a session when the connection breaks.
var errLost = errors.New("connection lost")

// silentResyncs is how many resyncs in a row may time out before a connected
// server that no longer answers counts as no audio server (SVC-04). One slow
// request, or timeouts between good resyncs, keep the connection (#339).
const silentResyncs = 4

// silentError ends a session whose server keeps the socket open but no longer
// answers. since is when the first unanswered request began: the silence after
// it is not a stable session (SVC-04).
type silentError struct{ since time.Time }

func (*silentError) Error() string {
	return fmt.Sprintf("the audio server does not answer: %d attempts in a row to read its state timed out", silentResyncs)
}

// newGuard is how long after a stream, capture device or output device
// appears Apptrol defends the volume and mute it set. PipeWire (WirePlumber) restores remembered
// settings shortly after something appears; when that lands after Apptrol's
// own change, it would undo it (PRIO-03; for outputs OUT-05, ADR 0027).
// Within this window, Apptrol sets its values again.
const newGuard = 3 * time.Second

// guard records what Apptrol set on a new stream or device.
type guard struct {
	until  time.Time
	volume *float64
	muted  *bool

	// read is the device's latest volume read or accepted write. A new name
	// or description waits for the mixer before defense resumes, so KeepOutput
	// and KeepDevice need the latest value (OUT-05, ADR 0027, INPUT-09,
	// ADR 0038). Streams leave it nil.
	read *float64
	// readMuted is the corresponding device mute (OUT-05, ADR 0027, #177,
	// INPUT-09, MUTE-07, ADR 0038).
	readMuted *bool
	// owedMute says the guard held a read within its window (heldMute) and
	// has not settled it yet: the change is hidden from the mixer, so the
	// guard outlives its window until it sets the mute again or finds it
	// right. The read's own defense settles it, or, while ownership is
	// pending, the mixer's answer: KeepOutput sets the mute, ReleaseOutput
	// lets it go. Without it, a window ending before the defense or the
	// answer left the device with the mute the server restored (OUT-05,
	// CTRL-06, #177 review).
	owedMute bool
	// For a stream, release clears the old defense. Hold mute changes
	// throughout the window so a server restore cannot reach a new owner
	// before it writes its own mute (CTRL-06, MUTE-07, PRIO-03).
	// For an output, released says the mixer released it and no
	// control has set a mute on it since. Within the window the guard still
	// holds its mute changes from the mixer, defending nothing: a default
	// change can give the device a control before the mixer reads such a
	// change, which would then be taken over as that control's (OUT-03,
	// MUTE-07, ADR 0038 point 6). The mixer ignores changes on a device no
	// control holds, and a control that takes it over writes its own mute.
	released bool
	// muteRefused says the server refused a write of the input's mute: the
	// guard's own restore, reported as DeviceMuteUnconfirmed, or the mixer's
	// SetDeviceMute. The mixer retries it on its backoff, so the guard sends
	// that mute no more until a mute write is accepted or the input is
	// released. Otherwise every notification within the window, a volume
	// change too, and a KeepDevice would send it again at once (INPUT-03,
	// INPUT-09, ADR 0049).
	muteRefused bool
	// Only the newest reported identity's answer can resume device defense
	// (INPUT-09, ADR 0038; OUT-05, ADR 0027).
	// Volume-only notifications do not answer it (CTRL-06, ADR 0027).
	generation uint64
	answered   bool
}

// check returns what to set again, given the current values. It is called
// with Backend.mu held; expired reports that the guard can be dropped.
func (g *guard) check(volume float64, muted bool) (setVol *float64, setMute *bool, expired bool) {
	return g.checkAt(time.Now(), volume, muted)
}

func (g *guard) checkAt(now time.Time, volume float64, muted bool) (setVol *float64, setMute *bool, expired bool) {
	if now.After(g.until) {
		return nil, nil, true
	}
	if g.volume != nil && math.Abs(volume-*g.volume) > 0.005 {
		setVol = g.volume
	}
	if g.muted != nil && muted != *g.muted {
		setMute = g.muted
	}
	return setVol, setMute, false
}

// due is check for an input, as defendDevice acts on it: a held mute debt
// outlives the window, and a refused mute waits for the mixer's backoff. It
// is called with Backend.mu held and changes nothing, so keepDevice can ask
// it while disconnected (INPUT-03, INPUT-09, ADR 0038, ADR 0049).
func (g *guard) due(volume float64, muted bool) (setVol *float64, setMute *bool, expired bool) {
	setVol, setMute, expired = g.check(volume, muted)
	if expired && g.owedMute && g.muted != nil && *g.muted != muted {
		setMute = g.muted
	}
	if g.muteRefused {
		setMute = nil // the mixer's backoff retries it (INPUT-03, ADR 0049)
	}
	return setVol, setMute, expired
}

func newGuardAt(now time.Time) *guard { return &guard{until: now.Add(newGuard)} }
func newGuardNow() *guard             { return newGuardAt(time.Now()) }

// outputRecheck is how long after a volume or mute write within the new-output
// guard's window the adapter reads the output again. The server answers a
// write once it has passed it on, not once the device has it: PipeWire 1.0
// can lose a write in a new device's first moments without reporting any
// change, so the guard, which acts on reported changes, would never see it
// (OUT-05, ADR 0027, #166; mute: #177).
//
//	write 30 % ─► success ─► (lost) ─► 200 ms: read 100 % ─► 30 % again ─► 200 ms: read 30 %
const outputRecheck = 200 * time.Millisecond

// ownMute is how long Apptrol waits to see the change its own mute caused.
// It only bounds how long the expected value is kept, e.g. when a write
// failed; it never hides a change (MUTE-07, #118).
const ownMute = time.Second

// muteWant is the mute Apptrol set last on a stream or device. The first mute
// change seen afterwards is Apptrol's own if it has this value, and was made
// outside Apptrol if it has the other one, even within ownMute: an unmute right
// after a hold-to-talk release must be undone, not ignored (INPUT-03, #118).
type muteWant struct {
	muted bool
	until time.Time
}

// ownVolume is how long Apptrol waits to see the notification caused by its
// own stream volume write. Unlike muteWant, it keeps a short queue so two
// writes in flight (e.g. a slider moved 10 -> 25 % during talk-over, or
// talk-over released to 80 % and pressed again to 25 %) are each recognized as
// Apptrol's own echo (PRIO-02, INPUT-04, #291).
const ownVolume = time.Second

// volumeEchoSlack matches a write rounded to PulseAudio's volume units
// (1/65536 ≈ 1.5e-5) without hiding a real 1 % or 0.1 % outside change.
const volumeEchoSlack = 1e-4

// maxOwnVolumes bounds the per-stream queue of expected volume echoes if a
// server stops echoing writes.
const maxOwnVolumes = 32

type volumeWant struct {
	volume float64
	until  time.Time
}

// Only the first missed write could have reached the server. Later writes
// fail fast until the next complete read (SVC-04, INPUT-04, #339).
// When ReleaseStream runs during a stall, released hides the old assignment's
// missed claim while keeping before/first/sent so a new owner's missed write
// during the same stall still recognizes if the old timed-out write landed
// (CTRL-06, PRIO-01, SVC-04, #292).
type missedVolume struct {
	seq       uint64 // sequence of first missed mixer SetStreamVolume; 0 if only a guard write missed or released
	before    float64
	hasBefore bool
	first     float64
	sent      bool
	released  bool
}

func pruneVolumeWant(q []volumeWant, now time.Time) []volumeWant {
	out := q[:0]
	for _, w := range q {
		if !now.After(w.until) {
			out = append(out, w)
		}
	}
	return out
}

func streamVolumes(streams []StreamInfo) map[uint32]float64 {
	if len(streams) == 0 {
		return nil
	}
	vols := make(map[uint32]float64, len(streams))
	for _, s := range streams {
		if s.Channels > 0 {
			vols[s.ID] = s.Volume
		}
	}
	return vols
}

// outsideMute reports whether a mute change to muted was made outside
// Apptrol, and uses up what Apptrol expected for key. It is called with
// Backend.mu held.
func outsideMute[K comparable](want map[K]muteWant, key K, muted bool) bool {
	w, ok := want[key]
	if !ok {
		return true
	}
	delete(want, key)
	return time.Now().After(w.until) || muted != w.muted
}

// Backend keeps a connection to the audio server, reports streams, capture
// devices and output devices (OUT-12, ADR 0027) as mixer events, and carries
// out volume and mute actions.
//
// Run and Apply may be called from different goroutines.
type Backend struct {
	log    *slog.Logger
	server string // "" = default

	// Wait before reconnecting: starts at retryMin, doubles up to retryMax.
	// A session must stay established for stableAfter before a disconnect
	// resets the wait and re-enables error-level audio_connection_lost logging
	// (SVC-04, #339).
	retryMin, retryMax, stableAfter time.Duration

	// Overridable in unit tests so reconnect and resync backoff can be tested
	// without wall-clock sleeps (SVC-04, #339).
	now   func() time.Time
	after func(time.Duration) <-chan time.Time

	mu         sync.Mutex
	cur        *conn
	channels   map[uint32]int            // channel count per stream, for setting volume
	devChans   map[string]int            // channel count per capture device
	outChans   map[string]int            // channel count per output device (OUT-01)
	outBalance map[string]*outputBalance // live channel ratios (OUT-15, ADR 0039)
	guards     map[uint32]*guard         // new streams
	devGuard   map[string]*guard         // new capture devices
	outGuard   map[string]*guard         // new output devices: volume and mute (OUT-05, ADR 0027, #177)
	// Never reset on removal or reconnect: an old buffered answer must not
	// acknowledge a new incarnation of the same name (CTRL-06, ADR 0027).
	outputGeneration uint64
	inputGeneration  uint64 // never reused across reconnects (INPUT-09, ADR 0038)
	// recheck carries the outputs to read again outputRecheck after a write
	// within the guard's window; session reads them in turn with the change
	// notifications (OUT-05, ADR 0027, #166).
	recheck chan string

	muteWant    map[uint32]muteWant     // the mute Apptrol last set on a stream
	volWant     map[uint32][]volumeWant // recent stream volumes Apptrol wrote (#291)
	devMuteWant map[string]muteWant     // the mute Apptrol last set on a device
	outMuteWant map[string]muteWant     // own output mute echoes (OUT-05, ADR 0027)

	// wire makes mute writes and event handling take turns, so a mute read by
	// handle is never older than the expected value it is compared with
	// (#118). Stream, input and output volume writes take it too, so the
	// new-stream, new-input and new-output guards never write a volume the
	// slider has moved away from in the meantime (CTRL-04, CTRL-05, PRIO-03,
	// #158; OUT-01, OUT-05, ADR 0027). Take it before mu.
	wire sync.Mutex

	// Protected by wire. levels holds the last accepted write or outside
	// observation before a stall, independent of the temporary echo queue.
	// stallAt records when the current stall episode began (zero when healthy),
	// so a new-stream guard active at stall start still restores once if the
	// first successful resync finishes after the 3 s window (SVC-04, PRIO-03).
	volumeSeq  uint64
	releaseSeq uint64
	levels     map[uint32]float64
	missed     map[uint32]missedVolume
	stallAt    time.Time

	// streamWrite, sourceWrite and outputWrite replace the write of a
	// stream's, an input's or an output device's volume in tests; nil writes
	// to the server.
	streamWrite     func(id uint32, channels int, v float64) error
	streamMuteWrite func(id uint32, muted bool) error
	sourceWrite     func(name string, channels int, v float64) error
	sourceMuteWrite func(name string, muted bool) error // input guard tests (INPUT-09, ADR 0038)
	outputWrite     func(name string, volumes proto.ChannelVolumes) error
	// outputMuteWrite replaces the write of an output device's mute in tests;
	// nil writes to the server (OUT-05, QA-11, #177).
	outputMuteWrite func(name string, muted bool) error
	// outputRead replaces recheckOutput's read of an output by name in tests;
	// nil reads from the server (OUT-05, QA-11, #166).
	outputRead func(name string) (SinkInfo, error)

	// beforeWire, if set, runs in Apply just before it waits for wire, so a
	// test knows when Apply waits instead of sleeping (QA-11); nil in use.
	beforeWire func()
	// afterHold, if set, runs in sinkEvent between heldMute and the guard's
	// defense, so a test can end the window there (QA-11, #177); nil in use.
	afterHold func()
}

func (b *Backend) nowTime() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// New returns a Backend. server is a PulseAudio server string; "" uses the
// default (PULSE_SERVER, or the user's pipewire-pulse socket).
func New(log *slog.Logger, server string) *Backend {
	return &Backend{log: log.With(logattr.Component(logattr.Audio)), server: server,
		retryMin: 500 * time.Millisecond, retryMax: 5 * time.Second, stableAfter: 5 * time.Second,
		recheck: make(chan string, 64)}
}

// Run connects and keeps the connection until ctx is canceled. It sends
// mixer.AudioLost at startup and when a connected attempt ends (ADR 0051).
// After each successful (re)connect it sends a full mixer.AudioSnapshot, then single changes:
// StreamAdded, StreamRemoved, DeviceAdded, DeviceRemoved, OutputAdded and
// OutputRemoved (OUT-12, ADR 0027). If the server goes away, Run logs it and
// reconnects (SVC-04). It returns ctx's error.
func (b *Backend) Run(ctx context.Context, out chan<- mixer.Event) error {
	return b.runWith(ctx, out, dial, b.session)
}

func (b *Backend) run(ctx context.Context, out chan<- mixer.Event,
	connect func(context.Context, string) (*conn, error), runSession func(context.Context, *conn, chan<- mixer.Event) error) error {
	return b.runWith(ctx, out, connect, func(ctx context.Context, k *conn, out chan<- mixer.Event, onReady func()) error {
		onReady()
		return runSession(ctx, k, out)
	})
}

func (b *Backend) runWith(ctx context.Context, out chan<- mixer.Event,
	connect func(context.Context, string) (*conn, error),
	runSession func(context.Context, *conn, chan<- mixer.Event, func()) error) error {
	now := b.now
	if now == nil {
		now = time.Now
	}
	after := b.after
	if after == nil {
		after = time.After
	}
	sendLost := func() error {
		select {
		case out <- mixer.AudioLost{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := sendLost(); err != nil {
		return err
	}
	wait := b.retryMin
	failed := false // the last attempt failed; don't repeat the error log
	for {
		k, err := connect(ctx, b.server)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !failed {
				b.log.Error("cannot connect to the audio server; retrying", logattr.Error(logattr.ErrAudioUnreachable, err))
				failed = true
			} else {
				b.log.Debug("audio server still unreachable", logattr.Error(logattr.ErrAudioUnreachable, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
		} else {
			established := false
			var establishedAt time.Time
			markEstablished := func() {
				established = true
				establishedAt = now()
			}
			err = runSession(ctx, k, out, markEstablished)
			b.setConn(nil)
			k.shutdown()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			end := now()
			if silent := (*silentError)(nil); errors.As(err, &silent) {
				end = silent.since
			}
			if established && end.Sub(establishedAt) >= b.stableAfter {
				wait = b.retryMin
				failed = false
			}
			if !failed {
				b.log.Error("lost the connection to the audio server; reconnecting", logattr.Error(logattr.ErrAudioLost, err))
				failed = true
			} else {
				b.log.Debug("audio server connection lost again; reconnecting", logattr.Error(logattr.ErrAudioLost, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
			if err := sendLost(); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(wait):
		}
		wait = min(wait*2, b.retryMax)
	}
}

// tracker remembers what was reported, so only real changes become events.
type tracker struct {
	streams map[uint32]mixer.Stream
	devices map[uint32]mixer.Device // by source index
	muted   map[uint32]bool         // last seen mute, by stream
	vol     map[uint32]float64      // last read volume, by stream (PRIO-02, INPUT-04)
	devMute map[uint32]bool         // last seen mute, by source index
	outputs map[uint32]mixer.Device // by sink index (OUT-12, ADR 0027)
	outMute map[uint32]bool         // last observed output mute (OUT-05, ADR 0027)
	// defaultSink is the default output last reported, "" if none (OUT-03, ADR 0038).
	defaultSink   string
	defaultSource string // default capture device (INPUT-09, ADR 0038)
}

// session runs one connection until it breaks or ctx ends.
func (b *Backend) session(ctx context.Context, k *conn, out chan<- mixer.Event, onReady func()) error {
	// Closing the socket when ctx ends unblocks any in-flight read or write
	// promptly during shutdown (SVC-05, #339).
	stop := context.AfterFunc(ctx, k.shutdown)
	defer stop()

	// Subscribe first, then read everything: nothing that happens in between is
	// missed, and events about things already read are recognized as known.
	if err := k.subscribe(); err != nil {
		return err
	}
	info, err := k.serverInfo()
	if err != nil {
		return err
	}
	b.log.Info("connected to the audio server", logattr.KeyAudioServer, fmt.Sprintf("%s %s", info.PackageName, info.PackageVersion))

	var t tracker
	send := func(ev mixer.Event) error {
		select {
		case out <- ev:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	resync := func(initial bool) (retErr error) {
		at := b.nowTime()
		b.wire.Lock()
		locked := true
		defer func() {
			if locked {
				if !initial && retErr != nil && ctx.Err() == nil && k.isPerRequestError(retErr) {
					b.noteStall(at)
					k.resyncPending.Store(true)
				}
				b.wire.Unlock()
			}
		}()
		k.overflow.Store(false)
		select {
		case <-k.resyncReq:
		default:
		}
		streams, err := k.streams()
		if err != nil {
			return err
		}
		sources, err := k.sources()
		if err != nil {
			return err
		}
		sinks, err := k.sinks()
		if err != nil {
			return err
		}
		info, err := k.serverInfo() // the default output may have changed since the last read (OUT-03)
		if err != nil {
			return err
		}
		prevStreams := t.streams
		t = tracker{streams: map[uint32]mixer.Stream{}, devices: map[uint32]mixer.Device{},
			muted: map[uint32]bool{}, vol: map[uint32]float64{}, devMute: map[uint32]bool{}, outputs: map[uint32]mixer.Device{}, outMute: map[uint32]bool{},
			defaultSink: info.DefaultSinkName, defaultSource: info.DefaultSourceName}
		chans, devChans, outChans := map[uint32]int{}, map[string]int{}, map[string]int{}
		for _, s := range streams {
			t.streams[s.ID] = s.Stream
			t.muted[s.ID] = s.Muted
			t.vol[s.ID] = s.Volume
			chans[s.ID] = s.Channels
		}
		b.mu.Lock()
		for i := range sources {
			b.inputGeneration++
			sources[i].Generation = b.inputGeneration
			d := sources[i]
			t.devices[d.Index] = d.Device
			t.devMute[d.Index] = d.Muted
			devChans[d.Name] = d.Channels
		}
		reason := "snapshot"
		if b.cur == k {
			reason = "resync"
		}
		b.resetOutputBalance(sinks, reason)
		for i := range sinks {
			b.outputGeneration++
			sinks[i].Generation = b.outputGeneration
			d := sinks[i]
			t.outputs[d.Index] = d.Device
			t.outMute[d.Index] = d.Muted
			outChans[d.Name] = d.Channels
		}
		b.cur, b.channels, b.devChans, b.outChans = k, chans, devChans, outChans
		b.devGuard, b.outGuard = map[string]*guard{}, map[string]*guard{}
		b.muteWant, b.devMuteWant = map[uint32]muteWant{}, map[string]muteWant{}
		recovery := b.resyncVolumes(streams, prevStreams, reason == "resync")
		b.outMuteWant = map[string]muteWant{}
		k.resyncPending.Store(false)
		b.mu.Unlock()
		b.wire.Unlock()
		locked = false
		snap := Snapshot(streams, sources, sinks, t.defaultSink, t.defaultSource)
		snap.StreamVolumes = streamVolumes(streams)
		snap.Resync = recovery
		return send(snap)
	}
	if err := resync(true); err != nil {
		return err
	}
	if onReady != nil {
		onReady()
	}

	now := b.now
	if now == nil {
		now = time.Now
	}
	after := b.after
	if after == nil {
		after = time.After
	}
	var (
		needResync    bool
		resyncWait    = b.retryMin
		resyncCh      <-chan time.Time
		timeoutLogged bool
		recovered     bool
		recoveredAt   time.Time
		unanswered    int // resyncs in a row that timed out
	)
	scheduleResync := func(at time.Time) time.Duration {
		if recovered && at.Sub(recoveredAt) >= b.stableAfter {
			resyncWait = b.retryMin
			timeoutLogged = false
		}
		recovered = false
		delay := resyncWait
		needResync = true
		k.resyncPending.Store(true)
		resyncCh = after(delay)
		resyncWait = min(resyncWait*2, b.retryMax)
		return delay
	}
	handleReqErr := func(err error, at time.Time) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !k.isPerRequestError(err) {
			return err
		}
		delay := scheduleResync(at)
		errType := logattr.ErrAudioApply
		msg := "audio server request failed; scheduling resync"
		repeatMsg := "audio server request failed again; scheduling resync"
		if isRequestTimeout(err) {
			errType = logattr.ErrAudioTimeout
			msg = "audio server request timed out; scheduling resync"
			repeatMsg = "audio server request still timing out; scheduling resync"
		}
		if !timeoutLogged {
			b.log.Warn(msg, logattr.Error(errType, err), logattr.KeyRetryDelay, delay.Seconds())
			timeoutLogged = true
		} else {
			b.log.Debug(repeatMsg, logattr.Error(errType, err), logattr.KeyRetryDelay, delay.Seconds())
		}
		return nil
	}
	// resyncAgain reads everything again and reports whether that worked. A
	// failed read schedules the next one, until silentResyncs in a row timed
	// out: then its error ends the session. A refusal is an answer, so it
	// starts the count again, as a good read does (SVC-04).
	resyncAgain := func() (bool, error) {
		at := now()
		err := resync(false)
		if err == nil {
			unanswered = 0
			return true, nil
		}
		if isRequestTimeout(err) && k.isPerRequestError(err) {
			unanswered++
		} else {
			unanswered = 0
		}
		if unanswered >= silentResyncs && ctx.Err() == nil {
			b.wire.Lock()
			since := b.stallAt
			b.wire.Unlock()
			return false, &silentError{since: since}
		}
		return false, handleReqErr(err, at)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-k.closed:
			return errLost
		case <-k.resyncReq:
			if needResync {
				continue
			}
			delay := scheduleResync(now())
			b.log.Debug("audio write timed out; scheduling resync", logattr.KeyRetryDelay, delay.Seconds())
		case <-resyncCh:
			resyncCh = nil
			ok, err := resyncAgain()
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			needResync = false
			recovered = true
			recoveredAt = now()
		case e := <-k.events:
			if needResync || k.resyncPending.Load() {
				continue
			}
			if k.overflow.Load() {
				b.log.Warn("too many audio changes at once; reading everything again")
				if _, err := resyncAgain(); err != nil {
					return err
				}
				continue
			}
			at := now()
			b.wire.Lock()
			if k.resyncPending.Load() {
				b.wire.Unlock()
				continue
			}
			evs, err := b.handle(k, &t, e)
			if err != nil && ctx.Err() == nil && k.isPerRequestError(err) {
				b.noteStall(at)
				k.resyncPending.Store(true)
			}
			b.wire.Unlock()
			if err := deliver(send, evs, err); err != nil {
				if err := handleReqErr(err, at); err != nil {
					return err
				}
			}
		case name := <-b.recheck:
			if needResync || k.resyncPending.Load() {
				continue
			}
			at := now()
			b.wire.Lock()
			if k.resyncPending.Load() {
				b.wire.Unlock()
				continue
			}
			evs, err := b.recheckOutput(k, &t, name)
			if err != nil && ctx.Err() == nil && k.isPerRequestError(err) {
				b.noteStall(at)
				k.resyncPending.Store(true)
			}
			b.wire.Unlock()
			if err := deliver(send, evs, err); err != nil {
				if err := handleReqErr(err, at); err != nil {
					return err
				}
			}
		}
	}
}

// deliver sends one notification's events, then returns its error for
// resync or reconnect. Events come with an error only when the mixer must
// learn of them before the reconnect: a guard mute restore lost with the
// connection (sourceEvent). Dropping it kept M dark while the input could be
// live, and the final mute skipped it (LED-04, SVC-07, SVC-04, ADR 0049).
func deliver(send func(mixer.Event) error, evs []mixer.Event, err error) error {
	for _, ev := range evs {
		if err := send(ev); err != nil {
			return err
		}
	}
	return err
}

// recheckOutput reads an output again after a volume or mute write within the
// new-output guard's window, so a write the server lost is set again (OUT-05,
// ADR 0027, #166, #177). It is called with wire held. An output without a
// guard is left alone; one that is gone or has a new name or description is
// left to its change notification, so the mixer still decides first (CTRL-06).
//
// The read goes through sinkEvent, as a change notification would: the
// tracker, the guard's hold and debt, and the outside check all see it, and
// its events go to the mixer. A private read path that updated only the
// guard left them disagreeing, and a late answer could then undo a newer
// change (MUTE-07, #177 review).
func (b *Backend) recheckOutput(k *conn, t *tracker, name string) ([]mixer.Event, error) {
	// A read-back belongs to the window: a guard kept past it for a debt
	// (owedMute) is not read again; its notifications still are (#177).
	b.mu.Lock()
	g := b.outGuard[name]
	open := g != nil && time.Now().Before(g.until)
	b.mu.Unlock()
	if !open {
		return nil, nil
	}
	read := k.sinkByName
	if b.outputRead != nil {
		read = b.outputRead
	}
	d, err := read(name)
	if err != nil {
		if IsGone(err) {
			return nil, nil
		}
		return nil, err
	}
	if old, known := t.outputs[d.Index]; !known || !sameOutputIdentity(old, d.Device) {
		return nil, nil
	}
	b.log.Debug("output read again after a write", logattr.KeyDeviceName, name)
	return b.sinkEvent(k, t, d.Index, false, func(uint32) (SinkInfo, error) { return d, nil })
}

// handle turns one change notification into mixer events, possibly none. One
// notification can carry several changes, e.g. a stream muted and corked.
func (b *Backend) handle(k *conn, t *tracker, e proto.SubscribeEvent) ([]mixer.Event, error) {
	kind := e.Event.GetType()
	switch e.Event.GetFacility() {
	case proto.EventSinkSinkInput:
		old, known := t.streams[e.Index]
		if kind != proto.EventRemove {
			s, err := k.stream(e.Index)
			switch {
			case err == nil:
				b.mu.Lock()
				b.channels[s.ID] = s.Channels
				if !known {
					b.guards[s.ID] = newGuardAt(b.nowTime())
				}
				b.mu.Unlock()
				wasMuted := t.muted[s.ID]
				t.muted[s.ID] = s.Muted
				wasVolume, volumeSeen := t.vol[s.ID]
				t.vol[s.ID] = s.Volume
				t.streams[s.ID] = s.Stream
				if known && mixer.SameStream(old, s.Stream) {
					defendedVol, err := b.defend(k, s) // a volume change and the like
					if err != nil {
						return nil, err
					}
					evs := streamUpdate(old, wasMuted, wasVolume, volumeSeen, defendedVol,
						s, b.outsideStreamMute, b.outsideStreamVolume)
					for _, ev := range evs {
						if change, ok := ev.(mixer.StreamVolumeChanged); ok {
							b.noteLevel(change.ID, change.Volume)
						}
					}
					return evs, nil
				}
				delete(b.levels, s.ID)
				if s.Channels > 0 {
					b.noteLevel(s.ID, s.Volume)
				}
				// A property change keeps the stream's outstanding write
				// echoes. Removal and snapshots clear them separately.
				return []mixer.Event{mixer.StreamAdded{Stream: s.Stream, Volume: s.Volume, VolumeKnown: s.Channels > 0}}, nil
			case !IsGone(err):
				return nil, err
			}
			// Gone before it could be read: treat as removed.
		}
		if !known {
			return nil, nil
		}
		delete(t.streams, e.Index)
		delete(t.muted, e.Index)
		delete(t.vol, e.Index)
		delete(b.levels, e.Index)
		b.mu.Lock()
		delete(b.channels, e.Index)
		delete(b.guards, e.Index)
		delete(b.muteWant, e.Index)
		delete(b.volWant, e.Index)
		b.mu.Unlock()
		return []mixer.Event{mixer.StreamRemoved{ID: e.Index}}, nil

	case proto.EventSource:
		return b.sourceEvent(k, t, e.Index, kind == proto.EventRemove, k.source)

	case proto.EventSink:
		return b.sinkEvent(k, t, e.Index, kind == proto.EventRemove, k.sink)

	case proto.EventServer:
		return serverChange(t, func() (string, string, error) {
			info, err := k.serverInfo()
			if err != nil {
				return "", "", err
			}
			return info.DefaultSinkName, info.DefaultSourceName, nil
		})
	}
	return nil, nil
}

// serverChange reads both defaults after a server notice and reports only
// changed names. read returns sink then source; tests replace it (INPUT-09,
// OUT-03, QA-11, ADR 0038).
func serverChange(t *tracker, read func() (string, string, error)) ([]mixer.Event, error) {
	sink, source, err := read()
	if err != nil {
		return nil, err
	}
	var evs []mixer.Event
	if sink != t.defaultSink {
		t.defaultSink = sink
		evs = append(evs, mixer.DefaultOutputChanged{Name: sink})
	}
	if source != t.defaultSource {
		t.defaultSource = source
		evs = append(evs, mixer.DefaultInputChanged{Name: source})
	}
	return evs, nil
}

// sinkEvent turns a change notification about the output device with index
// into mixer events. It reads the output through sinkRead, which keeps the
// channel count and the new-output guard and defends Apptrol's volume and mute
// on a known output, and leaves out mute changes that are not outside ones
// (OUT-05, MUTE-07, ADR 0027). read reads the sink by index; tests replace it
// (QA-11). It is called with wire held.
func (b *Backend) sinkEvent(k *conn, t *tracker, index uint32, removed bool, read func(uint32) (SinkInfo, error)) ([]mixer.Event, error) {
	old, known := t.outputs[index]
	var defendErr error
	var hold muteHold
	evs, err := outputChange(t, index, removed, func(index uint32) (SinkInfo, error) {
		d, err := read(index)
		if err == nil {
			// Whether the guard holds this read's mute is decided now, before
			// it writes: its window may end during the write (#177 review).
			hold = b.heldMute(d.Name, d.Muted)
			if b.afterHold != nil {
				b.afterHold()
			}
			defendErr = b.sinkRead(k, &d, known && sameOutputIdentity(old, d.Device))
		}
		return d, err
	})
	if err == nil {
		err = defendErr
	}
	filtered := evs[:0]
	for _, ev := range evs {
		if change, ok := ev.(mixer.OutputMuteChanged); ok && !b.outsideOutputMute(change.Name, change.Muted, hold) {
			continue
		}
		if r, ok := ev.(mixer.OutputRemoved); ok {
			b.mu.Lock()
			delete(b.outBalance, r.Name)
			delete(b.outChans, r.Name)
			delete(b.outGuard, r.Name)
			delete(b.outMuteWant, r.Name)
			b.mu.Unlock()
		}
		filtered = append(filtered, ev)
	}
	if err != nil {
		// The session sends a failed notification's events before it ends
		// (deliver); an output's are left to the reconnect snapshot, as
		// before (SVC-04, ADR 0049).
		return nil, err
	}
	return filtered, nil
}

// sinkRead keeps what Apply needs about an output device just read: its
// channel count, and a guard when it is new, so the volume and mute
// WirePlumber restores on it do not undo the ones Apptrol sets (OUT-05,
// ADR 0027, #177). same says that
// the device was known with the same name and description: then only its
// volume or mute changed. Defense stays paused until the newest reported
// generation is answered, even across those reads (CTRL-06, ADR 0027).
//
// A read that sees a new device, or a new name or description, is not
// defended yet: the match may be on the description, so only the mixer knows
// whether a control still holds the device. It answers with KeepOutput, which
// defends the volume read here at once, or ReleaseOutput, which lets it go
// (OUT-01, OUT-05, CTRL-06, ADR 0027).
//
//	read: description changed, volume 100 % ──► OutputAdded ──► mixer
//	  still matches ──► KeepOutput    ──► guard: 100 % ≠ 30 % ──► set 30 % again
//	  no longer     ──► ReleaseOutput ──► guard lets it go     ──► 100 % stays
func (b *Backend) sinkRead(k *conn, d *SinkInfo, same bool) error {
	b.mu.Lock()
	if !same {
		b.outputGeneration++
		d.Generation = b.outputGeneration
	}
	_, tracked := b.outChans[d.Name]
	b.outChans[d.Name] = d.Channels
	reason := "outside_change"
	if !tracked {
		reason = "new_device"
	} else if g := b.outGuard[d.Name]; g != nil && time.Now().Before(g.until) {
		reason = "guard_read"
	}
	b.observeOutputBalance(*d, reason)
	if !tracked {
		b.outGuard[d.Name] = newGuardNow()
	}
	if g := b.outGuard[d.Name]; g != nil {
		if !same {
			g.generation, g.answered = d.Generation, false
		}
		v, m := d.Volume, d.Muted
		g.read, g.readMuted = &v, &m
	}
	b.mu.Unlock()
	if !same {
		b.logOutputRead(*d, guardIdentityChanged)
		return nil
	}
	return b.defendOutput(k, *d)
}

// sameOutputIdentity ignores the adapter's ownership token when deciding
// whether matching needs another reported read (OUT-02, CTRL-06, ADR 0027).
func sameOutputIdentity(a, b mixer.Device) bool {
	return a.Name == b.Name && a.Description == b.Description
}

// outputChange returns the event for a change notification about the output
// device (sink) with index: OutputAdded when it appeared or its name or
// description changed, OutputRemoved when it is gone, nothing for a change of
// its volume, and OutputMuteChanged when mute changes (OUT-05, OUT-12,
// ADR 0027). The caller filters own mute echoes. read reads the sink; an output gone
// before it could be read counts as removed.
func outputChange(t *tracker, index uint32, removed bool, read func(uint32) (SinkInfo, error)) ([]mixer.Event, error) {
	old, known := t.outputs[index]
	if !removed {
		d, err := read(index)
		switch {
		case err == nil:
			wasMuted := t.outMute[index]
			if t.outMute == nil {
				t.outMute = map[uint32]bool{}
			}
			t.outMute[index] = d.Muted
			if known && sameOutputIdentity(old, d.Device) {
				if wasMuted != d.Muted {
					return []mixer.Event{mixer.OutputMuteChanged{Name: d.Name, Muted: d.Muted}}, nil
				}
				return nil, nil
			}
			t.outputs[index] = d.Device
			var evs []mixer.Event
			// The mute was read before rematching: a newly owning control
			// must apply its saved mute afterwards (OUT-05, ADR 0035).
			if known && old.Name == d.Name && wasMuted != d.Muted {
				evs = append(evs, mixer.OutputMuteChanged{Name: d.Name, Muted: d.Muted})
			}
			return append(evs, mixer.OutputAdded{Device: d.Device}), nil
		case !IsGone(err):
			return nil, err
		}
	}
	if !known {
		return nil, nil
	}
	delete(t.outputs, index)
	delete(t.outMute, index)
	return []mixer.Event{mixer.OutputRemoved{Name: old.Name}}, nil
}

// streamChanges returns the events for a known stream whose properties
// changed but whose identity did not: a mute made outside Apptrol (MUTE-07)
// and a pause or resume by its app (MEDIA-10). outsideMute tells whether a
// mute change came from outside Apptrol; it is only asked when the mute changed.
func streamChanges(old mixer.Stream, wasMuted bool, s StreamInfo, outsideMute func(id uint32, muted bool) bool) []mixer.Event {
	var evs []mixer.Event
	if s.Muted != wasMuted && outsideMute(s.ID, s.Muted) {
		evs = append(evs, mixer.StreamMuteChanged{ID: s.ID, Muted: s.Muted})
	}
	if s.Corked != old.Corked {
		evs = append(evs, mixer.StreamCorkChanged{ID: s.ID, Corked: s.Corked})
	}
	return evs
}

// streamUpdate returns the events for a known stream that changed. A volume
// that defend set again is not reported: it is the level the server restored
// and Apptrol rejected, and reporting it would let talk-over clamp a stream to
// a level it does not have; the rewrite's own notification settles the level
// instead, as a mute the guard holds back is settled (PRIO-03, PRIO-02, #291).
// outsideVolume filters out echoes of Apptrol's own writes so they are never
// mistaken for outside volume changes (INPUT-04, #291).
func streamUpdate(old mixer.Stream, wasMuted bool, wasVolume float64, volumeSeen, defendedVol bool,
	s StreamInfo, outsideMute func(id uint32, muted bool) bool,
	outsideVolume func(id uint32, vol float64) bool) []mixer.Event {
	evs := streamChanges(old, wasMuted, s, outsideMute)
	if defendedVol || (volumeSeen && wasVolume == s.Volume) {
		return evs
	}
	if outsideVolume != nil && !outsideVolume(s.ID, s.Volume) {
		return evs
	}
	return append(evs, streamLevel(s, wasVolume, volumeSeen)...)
}

// streamLevel reports a stream's volume when it differs from the previous
// read, and nothing when it does not. wasVolume is that read; seen says whether
// there was one. Apptrol never reverts a change made outside itself (PRIO-02),
// but talk-over keeps a stream that is already below its volume where it is, so
// the mixer needs the level (#291, INPUT-04).
func streamLevel(s StreamInfo, wasVolume float64, seen bool) []mixer.Event {
	if seen && wasVolume == s.Volume {
		return nil
	}
	return []mixer.Event{mixer.StreamVolumeChanged{ID: s.ID, Volume: s.Volume}}
}

// defend sets the volume and mute Apptrol chose for a new stream again if the
// server changed them within newGuard. defendedVol reports that it set the
// volume again: the read that made it do so is the level the server restored,
// not the one Apptrol wants, so the caller does not report it (PRIO-03, #291).
func (b *Backend) defend(k *conn, s StreamInfo) (defendedVol bool, err error) {
	var vol *float64
	var muted *bool
	b.mu.Lock()
	if g := b.guards[s.ID]; g != nil {
		var expired bool
		if vol, muted, expired = g.checkAt(b.nowTime(), s.Volume, s.Muted); expired {
			delete(b.guards, s.ID)
		}
	}
	b.mu.Unlock()

	if vol != nil {
		b.log.Debug("audio server changed the volume of a new stream; setting it again",
			logattr.KeyStreamID, s.ID, logattr.KeyStreamName, s.AppName,
			logattr.KeyVolume, percent(s.Volume), logattr.KeyWanted, percent(*vol))
		defendedVol = true
		if err := b.setStreamVolume(k, s.ID, s.Channels, *vol); err != nil && !IsGone(err) {
			if isRequestTimeout(err) || (k != nil && k.isPerRequestError(err)) {
				b.missGuardVolume(s.ID, s.Volume, s.Channels > 0, *vol, isRequestTimeout(err))
			}
			return defendedVol, err
		}
	}
	if muted != nil {
		b.log.Debug("audio server changed the mute of a new stream; setting it again",
			logattr.KeyStreamID, s.ID, logattr.KeyStreamName, s.AppName,
			logattr.KeyMuted, s.Muted, logattr.KeyWantMut, *muted)
		if err := b.setStreamMute(k, s.ID, *muted); err != nil && !IsGone(err) {
			return defendedVol, err
		}
	}
	return defendedVol, nil
}

// defendDevice waits for input ownership before restoring volume and mute;
// held mute debt outlives the window (INPUT-09, ADR 0038).
func (b *Backend) defendDevice(k *conn, d SourceInfo) error {
	var vol *float64
	var muted *bool
	b.mu.Lock()
	if g := b.devGuard[d.Name]; g != nil {
		pending := g.generation != 0 && !g.answered
		if !pending {
			var expired bool
			vol, muted, expired = g.due(d.Volume, d.Muted)
			if expired {
				delete(b.devGuard, d.Name)
			}
			g.owedMute = false
		}
	}
	b.mu.Unlock()

	// A refused volume restore must not skip the mute restore: the mute
	// keeps the microphone silent, so it is still attempted, and the
	// volume's error is returned after it (INPUT-03, INPUT-09, ADR 0049).
	// After a reply timeout or transport failure, wait for the next
	// resync or reconnect snapshot before writing again (SVC-04, INPUT-03, ADR 0049).
	var volErr error
	if vol != nil {
		b.log.Debug("audio server changed the volume of a new input; setting it again",
			logattr.KeyDeviceName, d.Name, logattr.KeyVolume, percent(d.Volume), logattr.KeyWanted, percent(*vol))
		if err := b.setSourceVolume(k, d.Name, d.Channels, *vol); err != nil && !IsGone(err) {
			if !isServerError(err) {
				if muted == nil {
					// Only the volume was due: no mute is in doubt, so
					// KeepDevice's caller lights nothing (LED-04, ADR 0049).
					return VolumeRestoreError{Err: guardLost{err: err}}
				}
				return guardLost{err: err, mute: true}
			}
			volErr = err
		}
	}
	if muted != nil {
		b.log.Debug("audio server changed the mute of a new input; setting it again",
			logattr.KeyDeviceName, d.Name, logattr.KeyMuted, d.Muted, logattr.KeyWantMut, *muted)
		if err := b.setSourceMute(k, d.Name, *muted); err != nil && !IsGone(err) {
			if !isServerError(err) {
				return guardLost{err: err, mute: true}
			}
			return muteRestoreError{err: err, volume: volErr}
		}
	}
	if volErr != nil {
		return VolumeRestoreError{Err: volErr}
	}
	return nil
}

// guardLost is a guard write awaiting resync or reconnect. It reads as
// ErrNotConnected, so the service leaves it to the reconnect snapshot instead
// of retrying it on a connection that is gone (SVC-04, INPUT-03, ADR 0049).
// mute says a mute restore was due and is now unconfirmed, whether its own
// write or the volume's before it was lost: a change notification reports
// it to the mixer before the session ends, so M stays lit through the
// outage and the final mute covers the input (LED-04, SVC-07, ADR 0049).
type guardLost struct {
	err  error
	mute bool
}

func (e guardLost) Error() string   { return ErrNotConnected.Error() + ": " + e.err.Error() }
func (e guardLost) Unwrap() []error { return []error{ErrNotConnected, e.err} }

// VolumeRestoreError is a failed guard restore of a new input's volume while
// its mute restore, if one was due, was accepted. The mute is not in doubt,
// so the service logs it without reporting an unconfirmed mute (INPUT-03,
// INPUT-09, ADR 0049). It also wraps a volume-only restore lost with the
// connection (a guardLost), which still reads as ErrNotConnected.
type VolumeRestoreError struct{ Err error }

func (e VolumeRestoreError) Error() string { return e.Err.Error() }
func (e VolumeRestoreError) Unwrap() error { return e.Err }

// muteRestoreError marks a failed guard restore of an input's mute, so a
// change notification can report a refusal to the mixer instead of ending
// the session. volume is the failed volume restore before it, if any
// (INPUT-03, INPUT-09, ADR 0049).
type muteRestoreError struct{ err, volume error }

func (e muteRestoreError) Error() string {
	if e.volume != nil {
		return e.err.Error() + "; volume: " + e.volume.Error()
	}
	return e.err.Error()
}

func (e muteRestoreError) Unwrap() []error {
	if e.volume != nil {
		return []error{e.err, e.volume}
	}
	return []error{e.err}
}

// defendOutput is defendDevice for output devices: their volume and mute,
// which Apptrol sets (OUT-01, OUT-05, OUT-06, ADR 0027, #177).
func (b *Backend) defendOutput(k *conn, d SinkInfo) error {
	b.mu.Lock()
	vol, state := b.checkOutputGuard(d.Name, d.Volume)
	muted := b.checkOutputMute(d.Name, d.Muted)
	b.mu.Unlock()
	b.logOutputRead(d, state)
	if err := b.restoreOutput(k, d.Name, d.Volume, vol); err != nil {
		return err
	}
	return b.restoreOutputMute(k, d.Name, d.Muted, muted)
}

// What the new-output guard decided about a read, for apptrol.audio.guard.state:
// the log then says why a volume was or was not set again (OUT-05, OUT-13,
// ADR 0027).
const (
	guardNone             = "no_guard"          // the output is not new, or nothing was read yet
	guardExpired          = "expired"           // the guard's 3 seconds are over
	guardNoVolume         = "no_volume_set"     // no control set it, or it was released
	guardAtWanted         = "at_wanted_volume"  // it reads what Apptrol set
	guardRestore          = "restore_volume"    // it reads something else: set again
	guardIdentityChanged  = "identity_changed"  // new, or a new name or description: the mixer decides first
	guardOwnershipPending = "ownership_pending" // no answer for the newest reported identity yet

	// Why the guard held a mute change it read, besides ownership_pending (#177).
	guardAtWantedMute = "at_wanted_mute" // it reads what Apptrol set
	guardRestoreMute  = "restore_mute"   // it reads the other one: set again
	guardReleased     = "released"       // no control holds it: held, set nothing (ADR 0038 point 6)
)

// checkOutputMute returns the mute to set again on an output that reads
// muted; it is called with mu held. Like the volume, a mute is only defended
// once the mixer answered the newest identity (OUT-05, CTRL-06, ADR 0027,
// #177).
//
// After the window it sets nothing, except a mute the guard still owes: a
// change it held back while ownership was pending is settled by the answer,
// once, and the guard is dropped then.
//
//	rename + unmuted (held) ─ window ends ─ KeepOutput ─► muted again ─► guard dropped
func (b *Backend) checkOutputMute(name string, muted bool) *bool {
	g := b.outGuard[name]
	if g == nil {
		return nil
	}
	pending := g.generation != 0 && !g.answered
	_, want, expired := g.check(0, muted)
	switch {
	case expired && g.owedMute && pending:
		return nil // still waiting for the answer
	case expired && g.owedMute:
		g.owedMute = false
		delete(b.outGuard, name)
		if g.muted != nil && *g.muted != muted {
			return g.muted
		}
		return nil
	case expired:
		delete(b.outGuard, name)
		return nil
	case pending:
		return nil
	}
	g.owedMute = false // answered within the window: set now, or nothing to set
	return want        // nil without a mute set, or when it reads that mute
}

// muteHold is whether the new-output guard held an output's mute when it was
// read: state says why (restore_mute, at_wanted_mute or ownership_pending),
// "" when it did not; remaining is how much of its window was left, in ms
// (OUT-05, OUT-13, #177).
type muteHold struct {
	state     string
	remaining int64
}

// heldMute reports whether the guard holds an output's mute that reads muted
// now: within its window, once a control set a mute, while the mixer has not
// answered the newest identity, or once it released the output. A released
// output's change is held but owes nothing: a default change may hand the
// device to a control before the mixer reads it (OUT-03, OUT-05, CTRL-06,
// ADR 0027, ADR 0035, ADR 0038 point 6, #177). It takes mu and drops nothing.
//
// A read it holds is owed (owedMute): the change is hidden from the mixer, so
// the guard must settle it, setting the mute again or finding it right, even
// when its window ends before it gets there. The same read's defense settles
// it, or, while ownership is pending, the mixer's answer (#177 review).
func (b *Backend) heldMute(name string, muted bool) muteHold {
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.outGuard[name]
	if g == nil || !time.Now().Before(g.until) {
		return muteHold{}
	}
	h := muteHold{remaining: time.Until(g.until).Milliseconds()}
	switch {
	case g.generation != 0 && !g.answered:
		h.state = guardOwnershipPending
	case g.released:
		h.state = guardReleased
	case g.muted == nil:
		return muteHold{}
	case *g.muted == muted:
		h.state = guardAtWantedMute
	default:
		h.state = guardRestoreMute
	}
	// Only a read that differs from the control's mute owes anything; one
	// that matches it settles what an earlier read owed. A debt for a read
	// that was already right could later undo a change made after the window
	// (#177 review).
	g.owedMute = g.muted != nil && *g.muted != muted
	return h
}

// checkOutputGuard returns the volume to set again on an output that reads
// volume, and why; it is called with mu held (OUT-05, ADR 0027).
func (b *Backend) checkOutputGuard(name string, volume float64) (*float64, string) {
	g := b.outGuard[name]
	if g == nil {
		return nil, guardNone
	}
	vol, _, expired := g.check(volume, false)
	switch {
	case expired:
		if !g.owedMute { // kept for checkOutputMute until the answer (#177)
			delete(b.outGuard, name)
		}
		return nil, guardExpired
	case g.generation != 0 && !g.answered:
		return nil, guardOwnershipPending
	case g.volume == nil:
		return nil, guardNoVolume
	case vol == nil:
		return nil, guardAtWanted
	}
	return vol, guardRestore
}

// keepOutput defends an output that a control still holds after a read saw
// it new, or with a new name or description: that read waited for the mixer
// (sinkRead), and its volume is checked now, without waiting for another
// change from the server (KeepOutput, OUT-05, ADR 0027). It is called with
// wire held, so no newer read can come in between.
func (b *Backend) keepOutput(name string, generation uint64) error {
	b.mu.Lock()
	if g := b.outGuard[name]; g != nil {
		if g.generation != generation {
			current := g.generation
			b.mu.Unlock()
			b.logStaleAnswer("KeepOutput", name, generation, current)
			return nil
		}
		g.answered = true
	}
	k := b.cur
	var vol *float64
	var read float64
	state := guardNone
	attrs := []any{logattr.KeyDeviceName, name}
	var muted *bool
	var readMuted bool
	if g := b.outGuard[name]; g != nil && g.read != nil {
		read = *g.read
		vol, state = b.checkOutputGuard(name, read)
		// Without a read (no guard, e.g. a snapshot) there is no volume to log.
		attrs = append(attrs, logattr.KeyVolume, percent(read))
	}
	// The mute last read is checked as well (#177); checkOutputGuard may have
	// dropped an expired guard, which then defends nothing.
	if g := b.outGuard[name]; g != nil && g.readMuted != nil {
		readMuted = *g.readMuted
		muted = b.checkOutputMute(name, readMuted)
		attrs = append(attrs, logattr.KeyMuted, readMuted)
	}
	b.mu.Unlock()
	b.log.Debug("output kept by a control; checking the volume and mute last read",
		append(attrs, logattr.KeyGuardState, state)...)
	if k == nil || k.resyncPending.Load() {
		return nil // the guards start again on a resync or reconnect
	}
	started := b.nowTime()
	if err := b.restoreOutput(k, name, read, vol); err != nil {
		return b.onApplyErr(k, err, started)
	}
	return b.onApplyErr(k, b.restoreOutputMute(k, name, readMuted, muted), started)
}

// logStaleAnswer logs, at debug, a KeepOutput or ReleaseOutput the guard
// ignored because the adapter reported a newer identity of the output since:
// only the newest answer may resume or end defense, and the log shows which
// answer lost to which identity (CTRL-06, OUT-13, ADR 0027).
func (b *Backend) logStaleAnswer(action, name string, answer, current uint64) {
	b.log.Debug("output ownership answer ignored; a newer identity was reported",
		logattr.KeyDeviceName, name, logattr.KeyAction, action,
		logattr.KeyOwnerAnswerGeneration, answer, logattr.KeyOwnerGeneration, current)
}

// restoreOutput sets vol again on an output whose read volume the guard
// rejected; nil sets nothing (OUT-05, ADR 0027).
func (b *Backend) restoreOutput(k *conn, name string, read float64, vol *float64) error {
	if vol == nil {
		return nil
	}
	attrs := []any{logattr.KeyDeviceName, name, logattr.KeyVolume, percent(read), logattr.KeyWanted, percent(*vol)}
	b.mu.Lock()
	if balance := b.outBalance[name]; balance != nil {
		attrs = append(attrs, balance.attributes()...)
		attrs = append(attrs, logattr.KeyChannelVolumes, channelPercents(balance.read),
			logattr.KeyWantedChannelVolumes, channelPercents(balance.scaled(*vol)))
	}
	b.mu.Unlock()
	b.log.Debug("audio server changed the volume of a new output; setting it again", attrs...)
	if err := b.setOutputVolume(k, name, *vol); err != nil && !IsGone(err) {
		return err
	}
	return nil
}

// restoreOutputMute sets muted again on an output whose read mute the guard
// rejected; nil sets nothing. A write the server accepts is read back like a
// volume write, as it may still not reach the device (OUT-05, ADR 0027, #166,
// #177).
func (b *Backend) restoreOutputMute(k *conn, name string, read bool, muted *bool) error {
	if muted == nil {
		return nil
	}
	b.log.Debug("audio server changed the mute of a new output; setting it again",
		logattr.KeyDeviceName, name, logattr.KeyMuted, read, logattr.KeyWantMut, *muted)
	if err := b.setOutputMute(k, name, *muted); err != nil && !IsGone(err) {
		return err
	}
	return nil
}

// setOutputVolume writes an output device's volume, through outputWrite in
// tests, and logs the server's answer at debug (OUT-01, OUT-13, ADR 0027).
//
// A write the server accepted is also the guard's last read: it runs with
// wire held, so no read can come in between, and a later restore is read
// again. Without it, a KeepOutput right after the mixer's first volume
// compared the read from before the write and set the volume twice (OUT-05,
// CTRL-06, ADR 0027). A failed write keeps the read it had.
//
// Accepted is not applied, though: within the guard's window the output is
// read again after outputRecheck, which sets a lost write again (#166).
func (b *Backend) setOutputVolume(k *conn, name string, v float64) error {
	balance, err := b.balanceForWrite(k, name)
	if err != nil {
		b.log.Debug("output volume request completed", logattr.KeyDeviceName, name,
			logattr.KeyWanted, percent(v), logattr.KeyAudioResult, "failed",
			logattr.Error(logattr.ErrAudioApply, err))
		return err
	}
	volumes := balance.scaled(v)
	channels := len(volumes)
	if b.outputWrite != nil {
		err = b.outputWrite(name, volumes)
	} else {
		err = k.setSinkVolume(name, volumes)
	}
	result := "success"
	if err != nil {
		result = "failed"
	}
	attrs := []any{logattr.KeyDeviceName, name, logattr.KeyAudioChannels, channels,
		logattr.KeyWanted, percent(v), logattr.KeyAudioResult, result}
	attrs = append(attrs, balance.attributes()...)
	attrs = append(attrs, logattr.KeyWantedChannelVolumes, channelPercents(volumes))
	guarded := false
	if err != nil {
		attrs = append(attrs, logattr.Error(logattr.ErrAudioApply, err))
	} else {
		b.mu.Lock()
		balance.written = slices.Clone(volumes)
		if g := b.outGuard[name]; g != nil {
			g.read = &v
			guarded = true
		}
		b.mu.Unlock()
	}
	b.log.Debug("output volume request completed", attrs...)
	if guarded {
		b.readAgain(name)
	}
	return err
}

// readAgain has session read an output again outputRecheck from now, after a
// write within the new-output guard's window (OUT-05, ADR 0027, #166, #177).
// A full queue drops the read, logged so that a lost write left unchecked
// shows in the log; reported changes are still defended.
func (b *Backend) readAgain(name string) {
	time.AfterFunc(outputRecheck, func() {
		select {
		case b.recheck <- name:
		default:
			b.log.Debug("output read again skipped; too many waiting", logattr.KeyDeviceName, name)
		}
	})
}

// logOutputRead logs, at debug, each read of an output device: its identity,
// volume and what the new-output guard made of it, including reads it skipped
// and why (OUT-05, OUT-13, ADR 0027).
func (b *Backend) logOutputRead(d SinkInfo, state string) {
	attrs := []any{logattr.KeyDeviceIndex, d.Index, logattr.KeyDeviceName, d.Name,
		logattr.KeyDeviceDescription, d.Description, logattr.KeyAudioChannels, d.Channels,
		logattr.KeyVolume, percent(d.Volume), logattr.KeyMuted, d.Muted, logattr.KeyGuardState, state,
		logattr.KeyChannelPositions, channelPositionCodes(d.Positions), logattr.KeyChannelVolumes, channelPercents(d.Volumes)}
	b.mu.Lock()
	if g := b.outGuard[d.Name]; g != nil {
		attrs = append(attrs, logattr.KeyGuardRemaining, max(0, time.Until(g.until).Milliseconds()))
		if g.volume != nil {
			attrs = append(attrs, logattr.KeyWanted, percent(*g.volume))
		}
		if g.muted != nil {
			attrs = append(attrs, logattr.KeyWantMut, *g.muted)
		}
	}
	b.mu.Unlock()
	b.log.Debug("output device read", attrs...)
}

// outsideStreamMute reports whether a stream's mute changing to muted was made
// by someone else: not the value Apptrol just set (muteWant), and not while
// the new-stream window is open, even between owners (PRIO-03).
func (b *Backend) outsideStreamMute(id uint32, muted bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if g := b.guards[id]; g != nil && b.nowTime().Before(g.until) {
		return false
	}
	return outsideMute(b.muteWant, id, muted)
}

// outsideStreamVolume reports whether a stream's volume changing to vol was
// made outside Apptrol, and consumes a matching unexpired own write if any
// (PRIO-02, INPUT-04, #291).
func (b *Backend) outsideStreamVolume(id uint32, vol float64) bool {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	q := pruneVolumeWant(b.volWant[id], now)
	for i, w := range q {
		if math.Abs(vol-w.volume) <= volumeEchoSlack {
			q = append(q[:i], q[i+1:]...)
			if len(q) == 0 {
				delete(b.volWant, id)
			} else {
				b.volWant[id] = q
			}
			return false
		}
	}
	if len(q) == 0 {
		delete(b.volWant, id)
	} else {
		b.volWant[id] = q
	}
	return true
}

// resyncVolumes consumes the old echo queue and missed writes under wire
// then mu, and preserves unexpired new-stream guards for surviving streams
// across a same-session resync (keeping the remaining window, no new full
// window). The read supersedes all queued notifications. A different level
// from both possible outcomes of the first write proves an outside adjustment
// unless a control move was missed or the stream is still guarded (SVC-04,
// PRIO-01, PRIO-02, PRIO-03, INPUT-04, INPUT-06, ADR 0020).
func (b *Backend) resyncVolumes(streams []StreamInfo, prevStreams map[uint32]mixer.Stream, sameSession bool) *mixer.StreamResync {
	now := b.nowTime()
	stallAt := b.stallAt
	b.stallAt = time.Time{}
	prevGuards := b.guards
	b.guards = map[uint32]*guard{}
	b.volWant = map[uint32][]volumeWant{}
	b.levels = streamVolumes(streams)
	missed := b.missed
	b.missed = nil
	if !sameSession {
		return nil
	}
	r := &mixer.StreamResync{Through: b.volumeSeq, ReleaseThrough: b.releaseSeq, Streams: make(map[uint32]mixer.ResyncStream)}
	for _, s := range streams {
		same := true
		known := true
		if prevStreams != nil {
			var old mixer.Stream
			old, known = prevStreams[s.ID]
			same = known && mixer.SameStream(old, s.Stream)
		}
		if !same {
			if !known {
				b.guards[s.ID] = newGuardAt(now)
			} else if g := prevGuards[s.ID]; g != nil && !now.After(g.until) {
				// Keep the remaining original window disarmed so a property
				// change during a stall never grants a fresh window or carries
				// the old assignment's values; a new owner's writes can still
				// be defended until g.until (CTRL-06, PRIO-03, #292).
				b.guards[s.ID] = &guard{until: g.until, released: true}
			}
			continue
		}
		var rs mixer.ResyncStream
		if g := prevGuards[s.ID]; g != nil {
			if !now.After(g.until) {
				b.guards[s.ID] = g
				if g.volume != nil {
					rs.Guarded = true
				}
			} else if !stallAt.IsZero() && !stallAt.After(g.until) && g.volume != nil {
				// The guard was still active when the stall began: restore its
				// wanted level once on this first successful resync without
				// extending the guard window (SVC-04, PRIO-03, INPUT-06, #339).
				rs.Guarded = true
			}
		}
		if w, ok := missed[s.ID]; ok && !w.released {
			rs.Missed = true
			rs.MissedSince = w.seq
			rs.Retry = !w.hasBefore || s.Channels == 0 ||
				math.Abs(s.Volume-w.before) <= volumeEchoSlack ||
				(w.sent && math.Abs(s.Volume-w.first) <= volumeEchoSlack)
		}
		if rs.Guarded || rs.Missed {
			r.Streams[s.ID] = rs
		}
	}
	return r
}

func (b *Backend) noteStall(at time.Time) {
	if b.stallAt.IsZero() {
		b.stallAt = at
	}
}

func (b *Backend) noteLevel(id uint32, volume float64) {
	if b.levels == nil {
		b.levels = make(map[uint32]float64)
	}
	b.levels[id] = volume
}

func (b *Backend) missVolume(a mixer.SetStreamVolume, sent bool) {
	if b.missed == nil {
		b.missed = make(map[uint32]missedVolume)
	}
	if w, ok := b.missed[a.StreamID]; ok {
		if w.seq == 0 {
			w.seq = b.volumeSeq
		}
		w.released = false
		b.missed[a.StreamID] = w
		return
	}
	before, hasBefore := b.levels[a.StreamID]
	b.missed[a.StreamID] = missedVolume{
		seq:       b.volumeSeq,
		before:    before,
		hasBefore: hasBefore,
		first:     a.Volume,
		sent:      sent,
	}
}

func (b *Backend) missGuardVolume(id uint32, before float64, hasBefore bool, want float64, sent bool) {
	if b.missed == nil {
		b.missed = make(map[uint32]missedVolume)
	}
	if _, ok := b.missed[id]; !ok {
		b.missed[id] = missedVolume{
			before:    before,
			hasBefore: hasBefore,
			first:     want,
			sent:      sent,
		}
	}
}

func (b *Backend) recordVolumeWant(id uint32, v float64) {
	clamped := math.Max(0, math.Min(mixer.MaxBoost, v))
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.volWant == nil {
		b.volWant = map[uint32][]volumeWant{}
	}
	q := pruneVolumeWant(b.volWant[id], now)
	if len(q) >= maxOwnVolumes {
		q = q[1:]
	}
	b.volWant[id] = append(q, volumeWant{volume: clamped, until: now.Add(ownVolume)})
}

// outsideDeviceMute is outsideStreamMute for capture devices. An open guard
// window suppresses a change; sourceEvent reaches this log only when ownership
// was answered, the guard is not released, and no control has set a mute.
// Log the decision after releasing mu (INPUT-09, LOG-15, ADR 0038).
func (b *Backend) outsideDeviceMute(name string, muted bool) bool {
	b.mu.Lock()
	if g := b.devGuard[name]; g != nil && time.Now().Before(g.until) {
		b.mu.Unlock()
		b.log.Debug("input mute change not taken over: the new-input guard window is open",
			logattr.KeyDeviceName, name, logattr.KeyMuted, muted)
		return false
	}
	outside := outsideMute(b.devMuteWant, name, muted)
	b.mu.Unlock()
	return outside
}

// outsideOutputMute reports whether an output's mute changing to muted was
// made outside Apptrol. Its own echo is not (MUTE-07, #118). Neither is any
// change while the new-output guard holds the device's mute: within its
// window the server's restore and an outside change cannot be told apart, so
// the guard sets the mute it holds again instead of the mixer taking the
// change over, as for new streams and inputs (OUT-05, PRIO-03, ADR 0027,
// #177). The guard holds a mute once a control set one, or while the mixer has
// not answered the newest identity yet; a released output holds none.
//
//	appears ─ write muted ─ echo ─ server: unmuted ─► not outside; muted again
//	                                ┤ 3 s ├─ applet: unmuted ─► outside; taken over
//
// hold is what heldMute said when the change was read, before the guard
// wrote anything: a window that ends during that write must not turn the
// restore it answered into an outside change (#177 review).
func (b *Backend) outsideOutputMute(name string, muted bool, hold muteHold) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if hold.state != "" {
		// An echo uses up what was expected; the other value leaves it for
		// the echo of the write that sets the mute again.
		if w, ok := b.outMuteWant[name]; ok && w.muted == muted {
			delete(b.outMuteWant, name)
			b.log.Debug("output mute echo ignored: matches Apptrol's write",
				logattr.KeyDeviceName, name, logattr.KeyMuted, muted)
			return false
		}
		b.log.Debug("output mute change not taken over: the new-output guard holds the mute",
			logattr.KeyDeviceName, name, logattr.KeyMuted, muted, logattr.KeyGuardState, hold.state,
			logattr.KeyGuardRemaining, hold.remaining)
		return false
	}
	outside := outsideMute(b.outMuteWant, name, muted)
	if !outside {
		b.log.Debug("output mute echo ignored: matches Apptrol's write",
			logattr.KeyDeviceName, name, logattr.KeyMuted, muted)
	} else if g := b.outGuard[name]; g != nil {
		// A change after the window is the user's and newer than one the
		// guard still owes: the answer must not undo it (MUTE-07, #177).
		g.owedMute = false
	}
	return outside
}

// Apply carries out a volume or mute action: of a stream, an input, or an
// output device (SetOutputVolume, OUT-01), or changes what a guard defends
// (CTRL-06, OUT-05). Other actions are ignored.
// Errors for streams that just ended can be checked with IsGone.
func (b *Backend) Apply(a mixer.Action) error {
	switch a.(type) {
	case mixer.SetStreamMute, mixer.ReleaseStream, mixer.SetDeviceMute, mixer.SetStreamVolume, mixer.SetDeviceVolume,
		mixer.SetOutputVolume, mixer.SetOutputMute, mixer.ReleaseOutput, mixer.KeepOutput, mixer.ForgetOutputVolume,
		mixer.KeepDevice, mixer.ReleaseDevice, mixer.ForgetDeviceVolume:
		// A volume waits for a guard write in progress, and the guard then
		// sees the new value: the latest slider position wins (CTRL-04,
		// CTRL-05, PRIO-03, #158; OUT-01, OUT-05, ADR 0027).
		if b.beforeWire != nil {
			b.beforeWire()
		}
		b.wire.Lock()
		defer b.wire.Unlock()
	}
	if a, ok := a.(mixer.KeepOutput); ok {
		return b.keepOutput(a.Device, a.Generation)
	}
	if a, ok := a.(mixer.KeepDevice); ok {
		return b.keepDevice(a.Device, a.Generation)
	}
	b.mu.Lock()
	k := b.cur
	var chans int
	var staleRelease *uint64 // the newest generation, if a release came for an older one
	forgot := false          // ForgetOutputVolume dropped a defended volume
	inputForgot := false     // input default takeover (INPUT-09, ADR 0038)
	var staleInputRelease *uint64
	switch a := a.(type) {
	case mixer.SetStreamVolume:
		// Count every volume action, including failed and skipped writes,
		// in the service's single mixer order (SVC-04, ADR 0015).
		b.volumeSeq++
		chans = b.channels[a.StreamID]
		if g := b.guards[a.StreamID]; g != nil {
			v := a.Volume
			g.volume = &v
		}
	case mixer.SetStreamMute:
		if g := b.guards[a.StreamID]; g != nil {
			m := a.Muted
			g.muted, g.released = &m, false
		}
	case mixer.ReleaseStream:
		b.releaseSeq++
		if w, ok := b.missed[a.StreamID]; ok {
			w.seq = 0
			w.released = true
			b.missed[a.StreamID] = w
		}
		if g := b.guards[a.StreamID]; g != nil {
			// Keep the original deadline for any new owner's writes.
			g.volume, g.muted, g.released = nil, nil, true
		}
	case mixer.SetDeviceVolume:
		chans = b.devChans[a.Device]
		if g := b.devGuard[a.Device]; g != nil {
			v := a.Volume
			g.volume = &v
		}
	case mixer.SetDeviceMute:
		if g := b.devGuard[a.Device]; g != nil {
			m := a.Muted
			g.muted = &m
			g.released = false
		}
	case mixer.SetOutputMute:
		// The guard defends the newest mute, so an M press within its window
		// is never undone by a restore of an older one (OUT-05, OUT-06, #177).
		// setOutputMute notes the echo to expect.
		// A control holds the output (again): no longer released (ADR 0038).
		if g := b.outGuard[a.Device]; g != nil {
			m := a.Muted
			g.muted, g.released = &m, false
		}
	case mixer.ReleaseDevice:
		if g := b.devGuard[a.Device]; g != nil {
			if g.generation == a.Generation {
				// No control asks for a mute any more, so no refusal waits
				// for the mixer's backoff (INPUT-03, ADR 0049).
				g.volume, g.muted, g.owedMute, g.muteRefused = nil, nil, false, false
				g.answered, g.released = true, true
			} else {
				current := g.generation
				staleInputRelease = &current
			}
		}
	case mixer.ForgetDeviceVolume:
		if g := b.devGuard[a.Device]; g != nil && g.volume != nil {
			g.volume = nil
			inputForgot = true
		}
	case mixer.SetOutputVolume:
		if g := b.outGuard[a.Device]; g != nil {
			v := a.Volume
			g.volume = &v
		}
	case mixer.ReleaseOutput:
		// No control holds the output any more: its guard stops defending
		// Apptrol's volume and mute, and only sets them again if a control
		// takes the output back within the window (OUT-01, CTRL-06, ADR 0027,
		// ADR 0035, #177).
		if g := b.outGuard[a.Device]; g != nil {
			if g.generation == a.Generation {
				g.answered, g.released = true, true
				g.volume, g.muted, g.owedMute = nil, nil, false
			} else {
				current := g.generation
				staleRelease = &current
			}
		}
	case mixer.ForgetOutputVolume:
		// A default control took the output over: it sets no volume until
		// moved, so an earlier owner's is no longer defended; the mute is
		// (OUT-03, ADR 0038 point 6).
		if g := b.outGuard[a.Device]; g != nil && g.volume != nil {
			g.volume = nil
			forgot = true
		}
	}
	b.mu.Unlock()
	if a, ok := a.(mixer.ReleaseDevice); ok && staleInputRelease != nil {
		b.logInputAnswer("ReleaseDevice", a.Device, a.Generation, *staleInputRelease)
	}
	if a, ok := a.(mixer.ForgetDeviceVolume); ok && inputForgot {
		b.log.Debug("input volume no longer defended; the new owner sets none until it is moved", logattr.KeyDeviceName, a.Device)
	}
	if a, ok := a.(mixer.ReleaseOutput); ok && staleRelease != nil {
		b.logStaleAnswer("ReleaseOutput", a.Device, a.Generation, *staleRelease)
	}
	if a, ok := a.(mixer.ForgetOutputVolume); ok && forgot {
		b.log.Debug("output volume no longer defended; the new owner sets none until it is moved",
			logattr.KeyDeviceName, a.Device)
	}
	if k == nil || k.resyncPending.Load() {
		if v, ok := a.(mixer.SetStreamVolume); ok && k != nil {
			b.missVolume(v, false)
		}
		switch a := a.(type) {
		case mixer.SetStreamVolume, mixer.SetStreamMute, mixer.SetDeviceVolume, mixer.SetDeviceMute, mixer.SetOutputVolume, mixer.SetOutputMute:
			return ErrNotConnected
		case mixer.ReleaseStream:
			if a.Unmute {
				return ErrNotConnected
			}
		}
		return nil
	}

	started := b.nowTime()
	switch a := a.(type) {
	case mixer.SetStreamVolume:
		if chans == 0 {
			s, err := k.stream(a.StreamID)
			if err != nil {
				if isRequestTimeout(err) {
					b.missVolume(a, false)
				}
				return b.onApplyErr(k, err, started)
			}
			chans = s.Channels
		}
		err := b.setStreamVolume(k, a.StreamID, chans, a.Volume)
		if isRequestTimeout(err) {
			b.missVolume(a, true)
		}
		return b.onApplyErr(k, err, started)
	case mixer.SetStreamMute:
		return b.onApplyErr(k, b.setStreamMute(k, a.StreamID, a.Muted), started)
	case mixer.ReleaseStream:
		if !a.Unmute {
			return nil
		}
		// Release the mute under wire without defending the cleanup write.
		return b.onApplyErr(k, b.setStreamMute(k, a.StreamID, false), started)
	case mixer.SetDeviceVolume:
		if chans == 0 {
			d, _, err := k.sourceByName(a.Device)
			if err != nil {
				return b.onApplyErr(k, err, started)
			}
			chans = d.Channels
		}
		return b.onApplyErr(k, b.setSourceVolume(k, a.Device, chans, a.Volume), started)
	case mixer.SetDeviceMute:
		return b.onApplyErr(k, b.setSourceMute(k, a.Device, a.Muted), started)
	case mixer.SetOutputMute:
		return b.onApplyErr(k, b.setOutputMute(k, a.Device, a.Muted), started)
	case mixer.SetOutputVolume:
		return b.onApplyErr(k, b.setOutputVolume(k, a.Device, a.Volume), started)
	}
	return nil
}

// onApplyErr signals the active session to resync after a per-request timeout
// in Apply, so the mixer's sent-mute cache and the server's state are
// reconciled without dropping the connection (SVC-04, ADR 0051, #339).
func (b *Backend) onApplyErr(k *conn, err error, started time.Time) error {
	if err != nil && k != nil && isRequestTimeout(err) && k.isPerRequestError(err) {
		b.noteStall(started)
		k.requestResync()
	}
	return err
}

// setOutputMute writes an output device's mute, through outputMuteWrite in
// tests, and logs the server's answer so an accepted write can be told apart
// from a later outside change (OUT-05/06, LOG-15, ADR 0016, ADR 0027). It is
// called with wire held.
//
// On success it notes the mute as Apptrol's own (wire is held throughout, so
// no event can run in between), also for a write the guard sets again
// (MUTE-07, #118); a failed write clears any earlier expectation so it is
// never remembered as done (#339). A write the server accepted is the guard's
// last read, as for the volume, and within the guard's window it is read back:
// accepted is not applied (#166, #177).
func (b *Backend) setOutputMute(k *conn, name string, muted bool) error {
	var err error
	if b.outputMuteWrite != nil {
		err = b.outputMuteWrite(name, muted)
	} else {
		err = k.setSinkMute(name, muted)
	}
	attrs := []any{logattr.KeyDeviceName, name, logattr.KeyMuted, muted,
		logattr.KeyAudioResult, "success"}
	guarded := false
	if err != nil {
		b.mu.Lock()
		delete(b.outMuteWant, name)
		b.mu.Unlock()
		attrs[len(attrs)-1] = "failed"
		attrs = append(attrs, logattr.Error(logattr.ErrAudioApply, err))
	} else {
		b.mu.Lock()
		if b.outMuteWant != nil {
			b.outMuteWant[name] = muteWant{muted: muted, until: time.Now().Add(ownMute)}
		}
		if g := b.outGuard[name]; g != nil {
			g.readMuted = &muted
			guarded = true
		}
		b.mu.Unlock()
	}
	b.log.Debug("output mute request completed", attrs...)
	if guarded {
		b.readAgain(name)
	}
	return err
}

// setStreamVolume writes a stream's volume, through streamWrite in tests
// (CTRL-04, #158), and remembers an accepted write so its notification is not
// mistaken for an outside change (INPUT-04, PRIO-02, #291).
func (b *Backend) setStreamVolume(k *conn, id uint32, channels int, v float64) error {
	var err error
	if b.streamWrite != nil {
		err = b.streamWrite(id, channels, v)
	} else {
		err = k.setStreamVolume(id, channels, v)
	}
	if err == nil {
		b.noteLevel(id, v)
		b.recordVolumeWant(id, v)
	}
	return err
}

// setStreamMute records the echo of an accepted write, including a guard
// correction or release, even if the guard ends before the echo (MUTE-07).
// A failed write clears any earlier expectation so it is never remembered
// as done (#339). The caller holds wire.
func (b *Backend) setStreamMute(k *conn, id uint32, muted bool) error {
	write := b.streamMuteWrite
	if write == nil {
		write = k.setStreamMute
	}
	if err := write(id, muted); err != nil {
		b.mu.Lock()
		delete(b.muteWant, id)
		b.mu.Unlock()
		return err
	}
	b.mu.Lock()
	if b.muteWant != nil {
		b.muteWant[id] = muteWant{muted: muted, until: time.Now().Add(ownMute)}
	}
	b.mu.Unlock()
	return nil
}

// setSourceVolume writes an input's volume while holding wire (CTRL-05, #158).
// Recording an accepted write prevents KeepDevice from defending the read
// that came before it. A later notification supplies a fresh read; a failed
// write leaves the previous read available for defense (INPUT-09, ADR 0038).
func (b *Backend) setSourceVolume(k *conn, name string, channels int, v float64) error {
	write := k.setSourceVolume
	if b.sourceWrite != nil {
		write = b.sourceWrite
	}
	if err := write(name, channels, v); err != nil {
		return err
	}
	b.mu.Lock()
	if g := b.devGuard[name]; g != nil {
		g.read = &v
	}
	b.mu.Unlock()
	return nil
}

func (b *Backend) setConn(k *conn) {
	b.mu.Lock()
	b.cur = k
	if k == nil {
		b.outBalance = nil
	}
	b.mu.Unlock()
}

// percent is a volume for the log: percent of normal, rounded.
func percent(v float64) int { return int(math.Round(v * 100)) }
