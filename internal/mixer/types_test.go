package mixer

import "testing"

func TestButtonKindString(t *testing.T) {
	tests := []struct {
		kind ButtonKind
		want string
	}{
		{ButtonS, "S"},
		{ButtonM, "M"},
		{ButtonR, "R"},
		{ButtonKind(-1), "button-1"},
		{ButtonKind(3), "button3"},
		{ButtonKind(99), "button99"},
	}
	for _, tc := range tests {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("ButtonKind(%d).String() = %q, want %q", int(tc.kind), got, tc.want)
		}
	}
}

func TestTransportButtonString(t *testing.T) {
	tests := []struct {
		btn  TransportButton
		want string
	}{
		{NoTransport, "none"},
		{TrackPrev, "track◀"},
		{Record, "●"},
		{TransportButton(-1), "transport-1"},
		{TransportButton(len(transportNames)), "transport12"},
		{TransportButton(99), "transport99"},
	}
	for _, tc := range tests {
		if got := tc.btn.String(); got != tc.want {
			t.Errorf("TransportButton(%d).String() = %q, want %q", int(tc.btn), got, tc.want)
		}
	}
}

func TestModeString(t *testing.T) {
	tests := []struct {
		mode Mode
		want string
	}{
		{ModeDefault, "default"},
		{ModeOff, "off"},
		{ModeShowPlayer, "show_player"},
		{Mode(-1), "mode-1"},
		{Mode(len(modeNames)), "mode9"},
		{Mode(99), "mode99"},
	}
	for _, tc := range tests {
		if got := tc.mode.String(); got != tc.want {
			t.Errorf("Mode(%d).String() = %q, want %q", int(tc.mode), got, tc.want)
		}
	}
}
