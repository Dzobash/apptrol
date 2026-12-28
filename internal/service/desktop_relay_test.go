package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// busDesktop is the session bus as the service knows it: an adapter with a
// D-Bus connection of its own (internal/desktop, ADR 0017, ADR 0018, MEDIA-01).
// The connection can end while the adapter keeps running, as it does on every
// lost connection inside desktop.Bus.Run (internal/desktop/desktop.go:318):
// Run then reports the loss with mixer.DesktopDisconnected (desktop.go:416) and
// waits to connect again (DESK-02).
//
// The test drives the connection: script gets the events it reports, and sent
// gets what became of each of them, in the order they were reported.
type busDesktop struct {
	player mixer.Player // the one media player this connection found

	script chan mixer.Event // what the connection reports next
	ending chan struct{}    // closed when the D-Bus connection ends
	sent   chan bool        // per report: true when the send completed, false when the connection ended first

	mu    sync.Mutex
	plays int // the Play and Pause commands the service sent
}

// Run has desktop.Bus.Run's shape: at connect it reports every player on the
// connection (desktop.go:571, ADR 0018), then whatever the connection reports,
// until the connection ends.
func (d *busDesktop) Run(ctx context.Context, out chan<- mixer.Event) error {
	d.sendLive(ctx, out, mixer.PlayerSnapshot{Players: []mixer.Player{d.player}})
	for {
		select {
		case ev := <-d.script:
			d.sent <- d.sendLive(ctx, out, ev)
		case <-d.ending:
			// The connection is gone, the adapter is not: what it reported is
			// stale now, and the service is told so (desktop.go:416, DESK-02).
			d.send(ctx, out, mixer.DesktopDisconnected{})
			<-ctx.Done()
			return ctx.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// sendLive is what the adapter promises the service about a report of its
// connection: it is dropped unless the service takes it before the connection
// ends, "so a full event channel does not hold a closed connection's player
// event back for later" (desktop.go:658-681). true means the service took it.
func (d *busDesktop) sendLive(ctx context.Context, out chan<- mixer.Event, ev mixer.Event) bool {
	select {
	case <-d.ending:
		return false
	default:
	}
	select {
	case out <- ev:
		return true
	case <-d.ending:
		return false
	case <-ctx.Done():
		return false
	}
}

// send hands over an event that is not the connection's own, as desktop.send
// does for the loss itself (desktop.go:416 and 682).
func (d *busDesktop) send(ctx context.Context, out chan<- mixer.Event, ev mixer.Event) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

func (d *busDesktop) Apply(a mixer.Action) error {
	_, err := d.ApplyWithSendTime(a)
	return err
}

// ApplyWithSendTime carries out a Play or Pause command and returns the
// timestamp (carrying Go's monotonic clock reading) when the send returned,
// as desktop.Bus does (OSD-12, #396).
func (d *busDesktop) ApplyWithSendTime(a mixer.Action) (time.Time, error) {
	cmd, ok := a.(mixer.PlayerCommand)
	if !ok {
		return time.Time{}, fmt.Errorf("busDesktop: unsupported action %T", a)
	}
	d.mu.Lock()
	if cmd.Command == mixer.CommandPlay || cmd.Command == mixer.CommandPause {
		d.plays++
	}
	d.mu.Unlock()
	return time.Now(), nil
}

// SetTray is not this test's business: the tray icon has its own tests (ADR 0053).
func (d *busDesktop) SetTray(desktop.TrayStatus) {}

// commands is how many Play and Pause commands the service sent.
func (d *busDesktop) commands() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.plays
}

// gatedDisplay is the screen with a gate: while held, Show waits, so the
// service's event loop stays inside one batch and reads nothing from its queue
// (service.go:337-357).
type gatedDisplay struct {
	*fakeDisplay
	held atomic.Bool
	gate chan struct{}
}

func (g *gatedDisplay) Show(m desktop.OSDFeedback) {
	if g.held.Load() {
		<-g.gate
	}
	g.fakeDisplay.Show(m)
}

// A report of a media player's connection must not reach the service after that
// connection has ended, also not while the service's event queue is full, and
// the loss of the connection must still reach it (DESK-02, MEDIA-01, OSD-12,
// ADR 0018).
//
// The adapter keeps that promise itself: desktop.sendLive drops an event whose
// connection ended before the service took it (desktop.go). An extra relay
// channel between the adapter and the service's event queue would break that
// contract by accepting the adapter's send while the service's queue is full
// and forwarding it only after room returns, since the relay only watches actx
// rather than a single D-Bus connection. The screen would then show an answer
// of a player that is gone, whereas OSD-12 requires nothing to be shown when
// the session bus goes.
func TestOSD12_TheEndOfAConnectionCancelsItsQueuedReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig)
		tab := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox.instance_1_1", Identity: "Firefox", Status: mixer.StatusPlaying}
		bus := &busDesktop{
			player: tab,
			script: make(chan mixer.Event, maxBatch+1),
			ending: make(chan struct{}),
			sent:   make(chan bool, maxBatch+1),
		}
		screen := &gatedDisplay{fakeDisplay: &fakeDisplay{quit: func() {}}, gate: make(chan struct{})}
		e.bus, e.display = bus, screen
		e.run()
		defer e.stop()

		// result says what became of the connection's next report: delivered is
		// the adapter's send result, done tells whether it is there yet.
		result := func() (delivered, done bool) {
			synctest.Wait()
			select {
			case delivered := <-bus.sent:
				return delivered, true
			default:
				return false, false
			}
		}

		// The connection's player is here, and its app's stream is live, so its
		// column's R is lit (ADR 0018 section 7).
		r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
		synctest.Wait()
		if !e.ctl.led(r2) {
			t.Fatalf("R2 is dark: the player of the connection did not reach the service (MEDIA-01)\nlog:\n%s", e.out.String())
		}

		// R on the playing player's column asks it to pause (ADR 0018 section 5),
		// and the screen then shows the player's own answer (OSD-12).
		e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 2})
		synctest.Wait()
		if got := bus.commands(); got != 1 {
			t.Fatalf("the service sent %d commands, want the Pause of the R press", got)
		}

		// A slow screen holds the service's event loop inside a batch, so its
		// queue fills up and stays full.
		screen.held.Store(true)
		e.send(slider(1, 30)) // a volume change shows on the screen (OSD-13)
		synctest.Wait()

		// Fill the queue: one report per slot (maxBatch, service.go:134 and 273).
		// The name belongs to no player the mixer knows, so these change nothing.
		gone := mixer.PlayerStatusChanged{BusName: "org.mpris.MediaPlayer2.vlc", Status: mixer.StatusPaused}
		for i := 0; i < maxBatch; i++ {
			bus.script <- gone
		}
		for i := 0; i < maxBatch; i++ {
			if delivered, done := result(); !done || !delivered {
				t.Fatalf("report %d filling the queue: delivered %v, done %v; want a completed send\nlog:\n%s", i, delivered, done, e.out.String())
			}
		}

		// The connection reports a pause of its player while the service's queue
		// is full, then the connection ends and the adapter lives on.
		bus.script <- mixer.PlayerStatusChanged{BusName: tab.BusName, Status: mixer.StatusPaused, ReceivedAt: time.Now()}
		deliveredBeforeEnd, doneBeforeEnd := result()
		close(bus.ending)
		deliveredAfterEnd, doneAfterEnd := result()

		switch {
		case doneBeforeEnd:
			t.Errorf("the adapter's report completed (delivered %v) while the service's queue was full: the relay took it (service.go:938-947), so the end of the connection cannot drop it (desktop.go:658-681)", deliveredBeforeEnd)
		case !doneAfterEnd:
			t.Errorf("the adapter's report of a connection that ended has no result")
		case deliveredAfterEnd:
			t.Errorf("the adapter's report was delivered although its connection ended first (desktop.go:666)")
		}

		// The service reads its queue again. The loss reaches it (DESK-02), and
		// the report of the connection that ended does not: the wait for the
		// player's answer ends with the session bus, and shows nothing then
		// (OSD-12).
		close(screen.gate)
		synctest.Wait()
		for _, call := range screen.take() {
			if strings.Contains(call, "paused") {
				t.Errorf("the screen showed %q, from a connection that had already ended (OSD-12, ADR 0018 section 5)", call)
			}
		}

		// The players of the ended connection are gone: a media key finds none
		// (DESK-02, MEDIA-05).
		e.send(mixer.TransportPressed{Button: mixer.Play})
		synctest.Wait()
		if got := bus.commands(); got != 1 {
			t.Errorf("the service sent %d commands, want only the Pause of the R press: the player of the ended connection is still known (DESK-02)", got)
		}
		if !strings.Contains(e.out.String(), "button has no function: no media player") {
			t.Errorf("the service did not report that no media player is left (DESK-02)\nlog:\n%s", e.out.String())
		}
	})
}
