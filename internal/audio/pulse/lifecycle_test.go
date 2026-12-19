package pulse

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// A subscription or initial read can fail after dialing, and an established
// connection can end with no intervening stream event (SVC-04, SOLO-08, ADR 0051).
func TestSOLO08_AudioLostAtStartupAndWhenAnAttemptEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := New(slog.New(slog.DiscardHandler), "")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		out := make(chan mixer.Event, 16)
		attempt, closed := 0, 0
		dial := func(context.Context, string) (*conn, error) {
			attempt++
			if attempt == 1 || attempt == 4 {
				return nil, errors.New("test dial failure")
			}
			return &conn{closed: make(chan struct{}), close: func() error {
				closed++
				return nil
			}}, nil
		}
		session := func(_ context.Context, _ *conn, out chan<- mixer.Event) error {
			switch attempt {
			case 2:
				return errors.New("test subscription failure")
			case 3:
				out <- mixer.AudioSnapshot{}
				return errLost // idle disconnect
			case 5:
				out <- mixer.AudioSnapshot{}
				cancel() // service shutdown is not an outage
				return ctx.Err()
			default:
				t.Fatalf("unexpected session on attempt %d", attempt)
				return nil
			}
		}
		if err := b.run(ctx, out, dial, session); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v, want cancellation", err)
		}
		close(out)
		var got []mixer.Event
		for ev := range out {
			got = append(got, ev)
		}
		want := []mixer.Event{
			mixer.AudioLost{},     // startup; failed dial adds nothing
			mixer.AudioLost{},     // subscribed connection attempt ended before a snapshot
			mixer.AudioSnapshot{}, // reconnected
			mixer.AudioLost{},     // idle disconnect; failed dial adds nothing
			mixer.AudioSnapshot{}, // reconnected before shutdown
		}
		if !reflect.DeepEqual(got, want) || closed != 3 {
			t.Fatalf("events = %#v, want %#v; closed %d connections, want 3", got, want, closed)
		}
	})
}
