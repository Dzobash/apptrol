package desktop

import (
	"errors"
	"log/slog"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// The on-screen display's log records (OSD-30, ADR 0052, Logging). None holds a text
// that was shown, nor anything that the service or the bus chose: a D-Bus error name or
// message can be any text.

// osdRecord is a record that OSD.writeRecords writes later, so nobody waits for the log
// (OSD-28).
type osdRecord struct {
	level slog.Level
	msg   string
	attrs []any
}

// maxRecords is how many records wait at most, if the log hangs.
const maxRecords = 64

// The fixed texts for exception.message (LOG-12).
var (
	errOSDNoService = errors.New("the service is not running and cannot be started")
	errOSDDenied    = errors.New("the bus does not allow the call")
	errOSDNoReply   = errors.New("no answer")
	errOSDNoMethod  = errors.New("the service does not know the call")
	errOSDOther     = errors.New("other D-Bus error")
	errOSDTimeout   = errors.New("no answer in time; this box waits for it")
	errOSDNoID      = errors.New("the answer names no notification")
	errOSDNoOwner   = errors.New("the bus did not say who shows notifications")
)

var osdErrorNames = map[string]error{
	"org.freedesktop.DBus.Error.ServiceUnknown": errOSDNoService,
	"org.freedesktop.DBus.Error.AccessDenied":   errOSDDenied,
	"org.freedesktop.DBus.Error.NoReply":        errOSDNoReply,
	"org.freedesktop.DBus.Error.UnknownMethod":  errOSDNoMethod,
}

// osdError returns the fixed text for the error answer called name.
func osdError(name string) error {
	if known := osdErrorNames[name]; known != nil {
		return known
	}
	return errOSDOther
}

// closeReason is why a notification closed, by the specification's numbers.
type closeReason uint32

const (
	closedExpired   closeReason = 1
	closedDismissed closeReason = 2 // by the user
	closedByCall    closeReason = 3 // by a CloseNotification
	closedUndefined closeReason = 4
)

// word returns the reason for the log; a service can send any number.
func (r closeReason) word() string {
	switch r {
	case closedExpired:
		return "expired"
	case closedDismissed:
		return "dismissed"
	case closedByCall:
		return "closed"
	}
	return "undefined"
}

// attrs returns what applies.
func (a OSDAbout) attrs() []any {
	var attrs []any
	for _, v := range [...]struct{ key, value string }{
		{logattr.KeyLayout, a.Layout}, {logattr.KeyControl, a.Control}, {logattr.KeyAppID, a.AppID},
		{logattr.KeyApp, a.AppName}, {logattr.KeyAppType, a.AppType}, {logattr.KeyButton, a.Button},
	} {
		if v.value != "" {
			attrs = append(attrs, v.key, v.value)
		}
	}
	return attrs
}

// recordSent is an acknowledged Notify. It does not say that anything is visible: that
// is the desktop's policy (OSD-29).
func recordSent(c osdContent) osdRecord {
	attrs := append(c.about.attrs(), logattr.KeyOSDEvent, string(c.event))
	if c.event == OSDVolume {
		attrs = append(attrs, logattr.KeyOSDValue, c.percent)
	}
	return osdRecord{slog.LevelDebug, "on-screen event sent", attrs}
}

// recordNotSent is a Notify that failed, or that has no answer yet.
func recordNotSent(c osdContent, err error) osdRecord {
	return osdRecord{slog.LevelDebug, "notification not sent",
		append(c.about.attrs(), logattr.KeyOSDEvent, string(c.event), logattr.Error(logattr.ErrNotificationNotSent, err))}
}

// recordNoService is the failed Notify that found out that there is no service.
func recordNoService(c osdContent) osdRecord {
	return osdRecord{slog.LevelWarn, "no notification daemon",
		append(c.about.attrs(), logattr.Error(logattr.ErrNoNotificationDaemon, errOSDNoService))}
}

func recordNotFound() osdRecord {
	return osdRecord{slog.LevelDebug, "notification service not known",
		[]any{logattr.Error(logattr.ErrNotificationNotSent, errOSDNoOwner)}}
}

func recordClosed(id uint32, reason closeReason) osdRecord {
	return osdRecord{slog.LevelDebug, "notification closed; replaces id forgotten",
		[]any{logattr.KeyOSDNotificationID, id, logattr.KeyOSDCloseReason, reason.word()}}
}

func recordWarningClosed(reason closeReason) osdRecord {
	return osdRecord{slog.LevelInfo, "problem notification closed; not sent again this outage",
		[]any{logattr.KeyOSDCloseReason, reason.word()}}
}
