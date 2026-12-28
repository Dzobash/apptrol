package launcher

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/mixer"
)

func TestOSD07_OutcomesOfALauncher(t *testing.T) {
	named := func(l mixer.LaunchApp, name string) mixer.LaunchApp { l.Launch.Name = &name; return l }
	app := func(r Result, name string) Outcome {
		return Outcome{Result: r, Name: ShownName{Text: name, Source: NameFromDesktopFile}}
	}
	running := &fakeSystemd{active: []string{"app-discord@0123abcd.service"}}
	for _, tc := range []struct {
		name   string
		launch mixer.LaunchApp
		sys    *fakeSystemd
		want   Outcome
	}{
		{"started", launchOf("discord"), &fakeSystemd{}, app(Started, "Discord")},
		{"started over D-Bus", launchOf("org.example.Bus"), &fakeSystemd{}, app(Started, "Bus app")},
		{"already running", skipLaunch("discord"), running, app(AlreadyRunning, "Discord")},
		{"not known", skipLaunch("org.example.Flat"), &fakeSystemd{listErr: errUnitLookup}, app(Inconclusive, "Flat")},
		{"not installed", launchOf("ghost"), &fakeSystemd{}, Outcome{Result: Failed}},
		{"configured name", named(launchOf("discord"), "Chat"), &fakeSystemd{},
			Outcome{Result: Started, Name: ShownName{Text: "Chat", Source: NameFromConfig}}},
		{"command", launchOf("", "/home/you/bin/lights-off", "secret"), &fakeSystemd{},
			Outcome{Result: Started, Command: true, Name: ShownName{Text: "lights-off", Source: NameFromProgram}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := newTestStarter(skipApps, tc.sys)
			s.procDir = fakeProc(t, "/usr/bin/other")
			if got := s.start(tc.launch); got != tc.want {
				t.Errorf("outcome = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestOSD07_AFailedStartIsReportedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _ := newTestStarter(skipApps, &fakeSystemd{})
		s.connect = func(context.Context) (systemd, error) { return nil, errors.New("no session bus") }
		got := make(chan Outcome, 8)
		s.Launch(launchOf("discord"), func(o Outcome) { got <- o })
		<-time.After(2 * startTimeout) // fake time: whatever Launch started is over
		synctest.Wait()
		if len(got) != 1 {
			t.Fatalf("%d outcomes, want one", len(got))
		}
		if o := <-got; o.Result != Failed || o.Name.Text != "Discord" {
			t.Errorf("outcome = %+v, want Discord failed", o)
		}
	})
}

// The time limit of a press also covers finding the app's desktop file: what is left
// of it is all that systemd gets.
func TestLAUNCH11_TheTimeLimitIncludesFindingTheApp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _ := newTestStarter(skipApps, &fakeSystemd{})
		s.apps = func(string) Apps {
			<-time.After(startTimeout - time.Second)
			return skipApps
		}
		s.connect = func(ctx context.Context) (systemd, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		begin := time.Now()
		if got := s.start(launchOf("discord")); got.Result != Failed {
			t.Errorf("outcome = %+v, want a failure", got)
		}
		if took := time.Since(begin); took != startTimeout {
			t.Errorf("the press took %v, want %v", took, startTimeout)
		}
	})
}

// TestOSD06_BlankNameRemainsAnOverrideThroughSetup checks the normal config to
// launcher path: an explicitly blank name is not an omitted name (OSD-06,
// OSD-08, ADR 0052).
func TestOSD06_BlankNameRemainsAnOverrideThroughSetup(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		want          ShownName
	}{
		{"omitted", "", ShownName{Text: "lights-off", Source: NameFromProgram}},
		{"empty", `, name = ""`, ShownName{}},
		{"spaces only", `, name = "   "`, ShownName{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, err := config.Parse("test.toml", []byte("[layouts.default.buttons]\nrecord = { command = [\"lights-off\"] "+tc.setting+"}\n"))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			button := mixer.LED{Transport: mixer.Record}
			launch := mixer.LaunchApp{Button: button, Launch: cfg.Setup().Launchers[button]}
			s, _, _ := newTestStarter(nil, &fakeSystemd{})
			want := Outcome{Result: Started, Command: true, Name: tc.want}
			if got := s.start(launch); got != want {
				t.Errorf("outcome = %+v, want %+v", got, want)
			}
		})
	}
}
