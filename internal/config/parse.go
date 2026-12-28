package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// rawConfig mirrors the file layout. Pointers distinguish "missing" from "empty".
type rawConfig struct {
	Controller struct {
		Port          *string `toml:"port"`
		AtLoginScreen *string `toml:"at_login_screen"`
	} `toml:"controller"`
	Log struct {
		Level    *string   `toml:"level"`
		Outputs  *[]string `toml:"outputs"`
		Journald struct {
			Format *string `toml:"format"`
		} `toml:"journald"`
		File struct {
			Path     *string `toml:"path"`
			Format   *string `toml:"format"`
			MaxSize  *string `toml:"max_size"`
			MaxFiles *int    `toml:"max_files"`
		} `toml:"file"`
	} `toml:"log"`
	// Apps, inputs and outputs each have their own table; all are read into
	// Config.Apps, as layouts refer to targets by id alone (CFG-18, ADR 0026).
	Apps    map[string]rawApp `toml:"apps"`
	Inputs  map[string]rawApp `toml:"inputs"`
	Outputs map[string]rawApp `toml:"outputs"`
	// A layout holds "control = app" entries and a buttons table; each
	// value is decoded once its type is known (see decodeLayouts).
	Layouts map[string]map[string]toml.Primitive `toml:"layouts"`
	Media   struct {
		Player *string `toml:"player"`
	} `toml:"media"`
	// [osd] configures the on-screen display (OSD-05, ADR 0052).
	OSD struct {
		Enabled *bool `toml:"enabled"`
	} `toml:"osd"`
}

// rawLayout is one [layouts.<name>] after decodeLayouts.
type rawLayout struct {
	controls map[string]string
	buttons  map[string]rawButton
}

type rawApp struct {
	Name *string `toml:"name"`
	// Type is the old form, read in [apps] only until 1.0 (CFG-19, ADR 0026).
	Type      *string   `toml:"type"`
	Match     *[]string `toml:"match"`
	Device    *string   `toml:"device"`
	Player    *[]string `toml:"player"` // outputs with match only (MEDIA-12, ADR 0045)
	MaxVolume *int      `toml:"max_volume"`
	TalkOver  *int      `toml:"talk_over_volume"`
}

// Defaults (docs/config.md).
const (
	defaultPort        = "nanoKONTROL2"
	defaultLevel       = "warn" // quiet in daily use; info shows what Apptrol does (LOG-02)
	defaultJournaldFmt = "text"
	defaultFileFmt     = "json"
	defaultMaxSize     = 10 << 20
	defaultMaxFiles    = 5
	defaultMaxVolume   = 100
)

// MaxVolumeLimit is the highest allowed max_volume in percent. Above it, the
// software amplification distorts badly; desktop mixers stop there too.
const MaxVolumeLimit = 150

var (
	idPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	controlPattern = regexp.MustCompile(`^(slider|knob)([1-9][0-9]*)$`)
	sizePattern    = regexp.MustCompile(`^\s*(\d+)\s*(B|KB|MB|GB)?\s*$`)

	validLevels        = []string{"debug", "info", "warn", "error"}
	validAtLoginScreen = []string{AtLoginScreenKeep, AtLoginScreenRelease}
	validOutputs       = []string{OutputJournald, OutputFile}
	validJournaldFmts  = []string{"text", "logfmt"}
	validFileFmts      = []string{"text", "json", "logfmt"}
)

// The configuration tables that define targets (CFG-18, ADR 0026), as named
// in messages and in apptrol.config.table.
const (
	tableApps    = "apps"
	tableInputs  = "inputs"
	tableOutputs = "outputs"
)

// problems collects validation messages.
type problems []Problem

func (p *problems) add(format string, args ...any) {
	*p = append(*p, Problem{Text: fmt.Sprintf(format, args...)})
}

// addWith adds a problem that is logged with attributes (ADR 0016).
func (p *problems) addWith(attrs []slog.Attr, format string, args ...any) {
	*p = append(*p, Problem{Text: fmt.Sprintf(format, args...), Attrs: attrs})
}

func parse(path string, data []byte) (*Config, []Warning, error) {
	var raw rawConfig
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, nil, &ValidationError{Path: path, Problems: []Problem{{Text: tomlError(err)}}}
	}

	// The decoder matches setting names case-insensitively, so two spellings of
	// one setting fill the same field and a random one of them wins. Reject the
	// file before any value is read, so the load never depends on that (CFG-07).
	if dups := duplicateSettings(md); len(dups) > 0 {
		return nil, nil, &ValidationError{Path: path, Problems: dups}
	}

	var errs problems
	var warnings []Warning
	layouts, brokenButtons := decodeLayouts(md, raw.Layouts, &errs)

	// Unknown keys are almost always typos; reject them (CFG-07).
	for _, k := range md.Undecoded() {
		// decodeLayouts already reports misplaced target settings, including
		// their nested values; do not report the same mistake twice (CFG-08).
		if len(k) >= 3 && strings.EqualFold(k[0], "layouts") {
			if _, target := targetSettings[k[2]]; target {
				continue
			}
			// A wrong value can leave known settings undecoded. Do not call
			// those settings, or keys below them, unknown; an unrelated unknown
			// key must still be reported in the same pass (CFG-08).
			if len(k) >= 4 && k[2] == "buttons" && brokenButtons[buttonPath{k[1], k[3]}] {
				if len(k) == 4 || knownButtonSetting(k[4]) {
					continue
				}
			}
		}
		errs.add("%s: unknown setting", k.String())
	}

	cfg := &Config{
		Apps:    map[string]App{},
		Layouts: map[string]Layout{},
	}

	// [controller]
	cfg.Controller.Port = defaultPort
	if raw.Controller.Port != nil {
		cfg.Controller.Port = strings.TrimSpace(*raw.Controller.Port)
		if cfg.Controller.Port == "" {
			errs.add("controller.port: must not be empty")
		}
	}
	cfg.Controller.AtLoginScreen = AtLoginScreenKeep
	if p := raw.Controller.AtLoginScreen; p != nil {
		cfg.Controller.AtLoginScreen = *p
		if !slices.Contains(validAtLoginScreen, *p) {
			errs.add("controller.at_login_screen: %q is not valid (use %s)", *p, orList(validAtLoginScreen)) // CFG-24
		}
	}

	// [log]
	parseLog(&raw, &cfg.Log, &errs)

	// All three target tables (CFG-18, CFG-19, CFG-20, ADR 0026).
	tableOf := parseTargets(&raw, cfg, &errs, &warnings)

	// [media]: an app, or an output with a player list, as only those have
	// players (CFG-15, MEDIA-06, MEDIA-12, ADR 0045).
	if p := raw.Media.Player; p != nil {
		cfg.Media.Player = *p
		switch app, ok := cfg.Apps[*p]; {
		case !ok:
			errs.add("media.player: app %q is not defined in [apps] or, with player, in [outputs]", *p)
		case app.Type == TypeInput:
			errs.add("media.player: %q is an input; name an app, or an output with player", *p)
		case app.Type == TypeOutput && app.Device == DeviceDefault:
			errs.add("media.player: %q is an output that follows the default output, which cannot have player; name an app, or an output with match and player", *p)
		case app.Type == TypeOutput && len(app.Player) == 0:
			errs.add("media.player: %q is an output without player; add player = [\"<player name>\"] under [outputs.%s], or name an app", *p, *p)
		}
	}

	// [osd] (OSD-05, ADR 0052).
	cfg.OSD.Enabled = true
	if raw.OSD.Enabled != nil {
		cfg.OSD.Enabled = *raw.OSD.Enabled
	}

	// [layouts.<name>]
	if len(raw.Layouts) == 0 {
		errs.add("layouts.%s: missing; assign apps to controls there", DefaultLayout)
	}
	names := make([]string, 0, len(layouts))
	for name := range layouts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		layout := Layout{Name: name}
		usedBy := map[string]string{} // app id -> control name
		controls := make([]string, 0, len(layouts[name].controls))
		for c := range layouts[name].controls {
			controls = append(controls, c)
		}
		sort.Strings(controls)
		for _, key := range controls {
			appID := layouts[name].controls[key]
			ctl, validControl := parseControl(key)
			if !validControl {
				errs.add("layouts.%s.%s: unknown control (use slider1–slider%d or knob1–knob%d)", name, key, NumColumns, NumColumns)
			}
			_, validApp := cfg.Apps[appID]
			if _, defined := tableOf[appID]; !defined {
				errs.add("layouts.%s.%s: app %q is not defined in [apps], [inputs] or [outputs]", name, key, appID)
			}
			if !validControl || !validApp {
				continue
			}
			if prev, dup := usedBy[appID]; dup {
				errs.add("layouts.%s.%s: app %q is already assigned to %s (each app may be on one control per layout)", name, key, appID, prev)
				continue
			}
			usedBy[appID] = key
			layout.Assignments = append(layout.Assignments, Assignment{Control: ctl, AppID: appID})
		}
		sortAssignments(layout.Assignments)
		layout.Buttons = parseButtons(name, layouts[name].buttons, layout, cfg.Apps, &errs)
		cfg.Layouts[name] = layout
		if name != DefaultLayout {
			warnings = append(warnings, warnf("layouts.%s: only the %q layout is used in this version; %q is ignored", name, DefaultLayout, name))
		}
	}
	if _, ok := raw.Layouts[DefaultLayout]; !ok && len(raw.Layouts) > 0 {
		errs.add("layouts.%s: missing; this version uses the layout named %q", DefaultLayout, DefaultLayout)
	}

	// Unused targets are harmless, but worth knowing (CFG-12, ADR 0026).
	for _, id := range cfg.AppIDs() {
		used := false
		for _, l := range cfg.Layouts {
			for _, a := range l.Assignments {
				if a.AppID == id {
					used = true
				}
			}
		}
		if !used {
			warnings = append(warnings, warnf("%s.%s: not assigned to any control", tableOf[id], id))
		}
	}

	if len(errs) > 0 {
		slices.SortFunc(errs, func(a, b Problem) int { return strings.Compare(a.Text, b.Text) })
		return nil, nil, &ValidationError{Path: path, Problems: errs}
	}
	warnings = append(warnings, overlaps(cfg)...)
	for _, at := range cfg.WhenLockedLaunchers() {
		warnings = append(warnings, warnf("%s: when_locked = true: this button starts its app also while the screen is locked, for anyone at the controller", at))
	}
	return cfg, warnings, nil
}

// parseTargets reads [apps], [inputs] and [outputs] into cfg.Apps, one map
// because layouts and [media] player refer to targets by id alone
// (CFG-18, ADR 0026 point 2). It returns the table each id is defined in, as
// the file names it, for messages.
//
// Until 1.0 an entry of [apps] may still carry the old type key (CFG-19,
// ADR 0026 point 3):
//
//	[apps.mic]                        read as  [inputs.mic]
//	type = "input"            ──────────────►  (one warning per load)
//
//	[apps.spotify]                    read as  [apps.spotify]
//	type = "app"              ──────────────►  (one warning per load)
func parseTargets(raw *rawConfig, cfg *Config, errs *problems, warnings *[]Warning) map[string]string {
	tableOf := map[string]string{}
	for _, table := range []string{tableApps, tableInputs, tableOutputs} {
		entries := raw.Apps
		switch table {
		case tableInputs:
			entries = raw.Inputs
		case tableOutputs:
			entries = raw.Outputs
		}
		ids := make([]string, 0, len(entries))
		for id := range entries {
			ids = append(ids, id)
		}
		sort.Strings(ids) // warnings in a fixed order
		for _, id := range ids {
			// An id in two tables would make "slider1 = id" ambiguous. The
			// error carries the id, so the log can be searched for it
			// (CFG-18, ADR 0026 point 7).
			if other, dup := tableOf[id]; dup {
				errs.addWith([]slog.Attr{slog.String(logattr.KeyAppID, id)},
					"%s.%s: the same id is defined in two tables ([%s] and [%s])", table, id, other, table)
				continue
			}
			tableOf[id] = table
			if app, ok := parseTarget(table, id, entries[id], errs, warnings); ok {
				cfg.Apps[id] = app
			}
		}
	}
	return tableOf
}

// parseTarget reads one target, preserving its table-derived kind so selectors
// and input-only settings cannot leak between kinds (CFG-18, CFG-20, ADR 0026).
// ok is false if the id itself is invalid.
func parseTarget(table, id string, ra rawApp, errs *problems, warnings *[]Warning) (app App, ok bool) {
	at := table + "." + id
	if !idPattern.MatchString(id) {
		errs.add("%s: id may only contain letters, digits, - and _ (up to 64 characters)", at)
		return App{}, false
	}
	app = App{ID: id, Name: id, Type: TypeApp, MaxVolume: defaultMaxVolume}
	switch table {
	case tableInputs:
		app.Type = TypeInput
	case tableOutputs:
		app.Type = TypeOutput
	}
	if ra.Name != nil && strings.TrimSpace(*ra.Name) != "" {
		app.Name = strings.TrimSpace(*ra.Name)
	}
	if ra.Type != nil {
		if table == tableApps {
			app.Type = oldType(at, id, *ra.Type, errs, warnings)
		} else {
			errs.add("%s.type: not used in [%s]; remove the line", at, table)
		}
	}
	// Check presence, not values: an explicitly empty selector is still present
	// and cannot be silently ignored (CFG-20, ADR 0027 point 2).
	if app.Type != TypeApp && (ra.Match == nil) == (ra.Device == nil) {
		errs.add("%s: set exactly one of match and device", at)
	}
	if ra.Device != nil {
		switch {
		case app.Type == TypeApp:
			errs.add("%s.device: only an input or output has it; put it under [inputs.<id>] or [outputs.<id>]", at)
		case *ra.Device != DeviceDefault:
			errs.add("%s.device: %q is not valid (use %q)", at, *ra.Device, DeviceDefault)
		default:
			app.Device = *ra.Device
		}
	}
	if ra.Match == nil && app.Type == TypeApp {
		errs.add("%s.match: missing; list at least one name fragment", at)
	}
	if ra.Match != nil {
		for i, m := range *ra.Match {
			m = strings.TrimSpace(m)
			if m == "" {
				errs.add("%s.match[%d]: empty fragment", at, i)
				continue
			}
			app.Match = append(app.Match, m)
			if app.Type != TypeApp && strings.HasSuffix(strings.ToLower(m), ".monitor") {
				*warnings = append(*warnings, monitorWarning(at, id, m))
			}
		}
		if len(*ra.Match) == 0 {
			errs.add("%s.match: empty; list at least one name fragment", at)
		}
	}
	if ra.Player != nil {
		app.Player = parsePlayer(at, app.Type, ra, errs)
	}
	if ra.MaxVolume != nil {
		app.MaxVolume = *ra.MaxVolume
		if app.MaxVolume < 1 || app.MaxVolume > MaxVolumeLimit {
			errs.add("%s.max_volume: %d is out of range (1–%d, in percent)", at, app.MaxVolume, MaxVolumeLimit)
		}
	}
	if ra.TalkOver != nil {
		app.TalkOverVolume = *ra.TalkOver
		switch {
		case app.Type != TypeInput:
			// Only inputs have it (CFG-16, CFG-18); an old-form input in
			// [apps] still counts as one until 1.0 (CFG-19).
			errs.add("%s.talk_over_volume: only an input has it; inputs go in [inputs.%s]", at, id)
		case app.TalkOverVolume < 0 || app.TalkOverVolume > 100:
			errs.add("%s.talk_over_volume: %d is out of range (0–100, in percent)", at, app.TalkOverVolume)
		}
	} else if app.Type == TypeInput {
		app.TalkOverVolume = DefaultTalkOverVolume
	}
	return app, true
}

// parsePlayer reads an output's player list: the media players whose sound
// goes to that output, for R and [media] player (MEDIA-12, ADR 0045). Only a
// fixed output may have one. An app's match already finds its players
// (MEDIA-03), inputs have none, and anything may play over the default
// output, so Apptrol could not tell which player R means there (ADR 0045
// point 2). It returns nil after any problem.
//
//	[outputs.x] match = […]      player = ["<player>"]   valid
//	[outputs.x] device = "default" player = […]        rejected
//	[apps.x] / [inputs.x]          player = […]        rejected
func parsePlayer(at, kind string, ra rawApp, errs *problems) []string {
	switch {
	case kind == TypeApp:
		errs.add("%s.player: only an output has it; an app's match already finds its media player", at)
		return nil
	case kind == TypeInput:
		errs.add("%s.player: only an output has it; inputs have no media player", at)
		return nil
	case ra.Device != nil && *ra.Device == DeviceDefault:
		errs.add("%s.player: only an output with match has it; any player can play over the default output, so R could not tell which one it means", at)
		return nil
	case ra.Match == nil:
		// No match: no selector, or a device value that is not valid. CFG-20
		// reports that; this says only what player needs.
		errs.add("%s.player: only an output with match has it", at)
		return nil
	case len(*ra.Player) == 0:
		errs.add("%s.player: empty; list at least one name fragment, or remove the line", at)
		return nil
	}
	var out []string
	ok := true
	for i, p := range *ra.Player {
		if p = strings.TrimSpace(p); p == "" {
			errs.add("%s.player[%d]: empty fragment", at, i)
			ok = false
			continue
		}
		out = append(out, p)
	}
	if !ok {
		return nil
	}
	return out
}

// oldType reads the type key of the old form and returns the target's type
// (CFG-19, ADR 0026 point 3). In [apps], "input" and "app" are still read,
// each with a warning naming the table to move the entry to; anything else
// is rejected. "output" never was a type of the old form, but an output is
// what such an entry most likely means, so its error names [outputs.<id>]
// (CFG-20). The caller rejects type in the other tables.
//
// Like the warning, each error carries the app's id and the table it points
// to, so the decision and its reason can be filtered by app and table, not
// only found by searching the text (CFG-19, CFG-20, ADR 0016, ADR 0026
// point 7).
func oldType(at, id, value string, errs *problems, warnings *[]Warning) string {
	var to, text string
	switch value {
	case TypeInput:
		to = tableInputs
		text = fmt.Sprintf("%s: type = %q is the old form; move it to [%s.%s]", at, value, to, id)
	case TypeApp:
		to = tableApps
		text = fmt.Sprintf("%s: type = %q is the old form; remove the line, as [apps] holds only apps", at, value)
	case TypeOutput:
		errs.addWith(targetAttrs(id, tableOutputs),
			"%s.type: %q is not valid; [apps] holds only apps, and outputs go in [%s.%s]", at, value, tableOutputs, id)
		return TypeApp
	default:
		errs.addWith(targetAttrs(id, tableInputs),
			"%s.type: %q is not valid; [apps] holds only apps, and inputs go in [%s.%s]", at, value, tableInputs, id)
		return TypeApp
	}
	*warnings = append(*warnings, Warning{
		Text:    text,
		Message: "config uses an old form; move the entry to its own table",
		Attrs:   targetAttrs(id, to),
	})
	if to == tableInputs {
		return TypeInput
	}
	return TypeApp
}

// targetAttrs names an entry of [apps] and the table it belongs in, for the
// old-form warning and errors (CFG-19, CFG-20, ADR 0016).
func targetAttrs(id, table string) []slog.Attr {
	return []slog.Attr{
		slog.String(logattr.KeyAppID, id),
		slog.String(logattr.KeyConfigTable, table),
	}
}

// targetSettings names the settings that belong to a target rather than a
// layout control, each with the tables it belongs in, so a misplaced setting
// gets a hint naming the right table (CFG-08). Each kind has its own table
// (CFG-18, CFG-20, ADR 0026); type is the old form, in [apps] only (CFG-19).
var targetSettings = map[string]string{
	"name":             "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
	"match":            "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
	"max_volume":       "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
	"talk_over_volume": "an input setting, not a control; put it under [inputs.<id>]",
	"device":           "an input or output setting, not a control; put it under [inputs.<id>] or [outputs.<id>]",
	"player":           "an output setting, not a control; put it under [outputs.<id>]",
	"type":             "an app setting, not a control; put it under [apps.<id>]",
}

// settingTable reports whether the children of the table at path are setting
// names, which the decoder matches case-insensitively. Names the user chooses
// are left out, because the decoder keeps those apart: a target id, a layout
// name, a control name and a button name each stay case-sensitive (CFG-07).
func settingTable(path []string) bool {
	switch len(path) {
	case 0: // controller, log, apps, inputs, outputs, layouts, media, osd
		return true
	case 1: // [controller], [log], [media], [osd]
		switch {
		case strings.EqualFold(path[0], "controller"),
			strings.EqualFold(path[0], "log"),
			strings.EqualFold(path[0], "media"),
			strings.EqualFold(path[0], "osd"):
			return true
		}
	case 2: // [apps.<id>], and the nested [log.file] and [log.journald]
		switch {
		case strings.EqualFold(path[0], tableApps),
			strings.EqualFold(path[0], tableInputs),
			strings.EqualFold(path[0], tableOutputs):
			return true
		case strings.EqualFold(path[0], "log"):
			return strings.EqualFold(path[1], "file") || strings.EqualFold(path[1], "journald")
		}
	case 4: // [layouts.<name>.buttons.<button>]; decodeLayouts requires literal "buttons".
		return strings.EqualFold(path[0], "layouts") && path[2] == "buttons"
	}
	return false
}

// foldName maps every spelling that strings.EqualFold treats as equal to one
// text. Runes without a fold partner stay unchanged; for the others, walking
// the SimpleFold cycle and lowering its smallest rune gives one stable spelling
// for both map keys and messages.
func foldName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.SimpleFold(r) == r {
			return r
		}
		first := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			first = min(first, f)
		}
		return unicode.ToLower(first)
	}, name)
}

// duplicateSettings reports each setting that the file writes in more than one
// spelling, such as level and Level in the same table. The decoder matches both
// to one field, so one of them wins by chance: without this check the value in
// effect, and the errors that value causes, would differ between two loads of
// the same file (CFG-07).
func duplicateSettings(md toml.MetaData) problems {
	// spellings holds every way the file writes one setting, by the setting's
	// path folded with foldName, where a name the user chooses keeps its case.
	spellings := map[string]map[string]bool{}
	for _, key := range md.Keys() {
		folded := make([]string, len(key))
		for i, name := range key {
			if !settingTable(key[:i]) {
				folded[i] = name
				continue
			}
			folded[i] = foldName(name)
			at := strings.Join(folded[:i+1], "\x00")
			if spellings[at] == nil {
				spellings[at] = map[string]bool{}
			}
			spellings[at][name] = true
		}
	}

	// Each setting written more than one way is reported once, so a file with
	// several such mistakes names them all, in the same order every time.
	var errs problems
	for at, set := range spellings {
		if len(set) < 2 {
			continue
		}
		names := make([]string, 0, len(set))
		for name := range set {
			names = append(names, name)
		}
		sort.Strings(names) // always the same message, whatever the file order
		parts := strings.Split(at, "\x00")
		if table := strings.Join(parts[:len(parts)-1], "."); table != "" {
			errs.add("%s: %s are the same setting; keep one", table, andList(names))
		} else {
			errs.add("%s are the same setting; keep one", andList(names))
		}
	}
	sort.Slice(errs, func(i, j int) bool { return errs[i].Text < errs[j].Text })
	return errs
}

// buttonPath names one [layouts.<name>.buttons.<button>] as it is written.
type buttonPath struct {
	layout, button string
}

// knownButtonSetting derives the decoder's field names from rawButton, so a
// new field cannot be forgotten when a broken button leaves keys undecoded.
// The decoder matches these names case-insensitively (CFG-07, CFG-08).
func knownButtonSetting(name string) bool {
	typ := reflect.TypeOf(rawButton{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := strings.Split(field.Tag.Get("toml"), ",")[0]
		if tag == "-" {
			continue
		}
		if tag == "" {
			tag = field.Name // the decoder's default for an untagged field
		}
		if strings.EqualFold(name, tag) {
			return true
		}
	}
	return false
}

// decodeLayouts decodes each [layouts.<name>]: "control = app" entries as
// text, and the buttons table (CFG-13). It runs before the check for unknown
// keys, which only sees what was decoded. It also returns the buttons it
// reported a wrong value for, so known settings left undecoded are not called
// unknown (while genuinely unknown keys still are).
func decodeLayouts(md toml.MetaData, raw map[string]map[string]toml.Primitive, errs *problems) (map[string]rawLayout, map[buttonPath]bool) {
	out := map[string]rawLayout{}
	broken := map[buttonPath]bool{}
	for name, entries := range raw {
		l := rawLayout{controls: map[string]string{}, buttons: map[string]rawButton{}}
		for key, prim := range entries {
			if hint, ok := targetSettings[key]; ok {
				errs.add("layouts.%s.%s: %s is %s", name, key, key, hint)
				continue
			}
			if key == "buttons" {
				// Each button is decoded on its own: a wrong value in one of
				// them would end the decoding of the whole table and leave the
				// buttons and settings after it behind, making known settings
				// look unknown in a random order (CFG-08).
				var buttons map[string]toml.Primitive
				if err := md.PrimitiveDecode(prim, &buttons); err != nil {
					errs.add("%s", valueError(err))
					continue
				}
				for button, buttonPrim := range buttons {
					var rb rawButton
					if err := md.PrimitiveDecode(buttonPrim, &rb); err != nil {
						errs.add("%s", valueError(err))
						broken[buttonPath{name, button}] = true
						continue
					}
					l.buttons[button] = rb
				}
				continue
			}
			var appID string
			if err := md.PrimitiveDecode(prim, &appID); err != nil {
				errs.add("layouts.%s.%s: expected an app id in quotes, e.g. %s = \"spotify\"", name, key, key)
				continue
			}
			l.controls[key] = appID
		}
		out[name] = l
	}
	return out, broken
}

var mismatchPattern = regexp.MustCompile(`line (\d+) \(last key "([^"]+)"\): type mismatch for [^:]+: expected (\w+) but found (\w+)`)

// valueError describes a value of the wrong type inside a button table, with
// its line and key.
func valueError(err error) string {
	if m := mismatchPattern.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Sprintf("line %s: %s: expected %s, found %s", m[1], m[2], describeGoType(m[3]), describeTOMLType(m[4]))
	}
	return tomlError(err)
}

func parseLog(raw *rawConfig, l *Log, errs *problems) {
	l.Level = defaultLevel
	if raw.Log.Level != nil {
		l.Level = *raw.Log.Level
		if !contains(validLevels, l.Level) {
			errs.add("log.level: %q is not valid (use %s)", l.Level, orList(validLevels))
		}
	}

	l.Outputs = []string{OutputJournald}
	if raw.Log.Outputs != nil {
		l.Outputs = nil
		seen := map[string]bool{}
		for _, o := range *raw.Log.Outputs {
			if !contains(validOutputs, o) {
				errs.add("log.outputs: %q is not valid (use %s)", o, orList(validOutputs))
				continue
			}
			if !seen[o] {
				seen[o] = true
				l.Outputs = append(l.Outputs, o)
			}
		}
		if len(*raw.Log.Outputs) == 0 {
			errs.add("log.outputs: empty; use %q, %q or both", OutputJournald, OutputFile)
		}
	}

	l.Journald.Format = defaultJournaldFmt
	if f := raw.Log.Journald.Format; f != nil {
		l.Journald.Format = *f
		if !contains(validJournaldFmts, *f) {
			errs.add("log.journald.format: %q is not valid (use %s)", *f, orList(validJournaldFmts))
		}
	}

	l.File.Format = defaultFileFmt
	if f := raw.Log.File.Format; f != nil {
		l.File.Format = *f
		if !contains(validFileFmts, *f) {
			errs.add("log.file.format: %q is not valid (use %s)", *f, orList(validFileFmts))
		}
	}

	if p := raw.Log.File.Path; p != nil && strings.TrimSpace(*p) != "" {
		expanded, err := expandHome(strings.TrimSpace(*p))
		switch {
		case err != nil:
			errs.add("log.file.path: %v", err)
		case !filepath.IsAbs(expanded):
			errs.add("log.file.path: %q must be an absolute path or start with ~/", *p)
		default:
			l.File.Path = filepath.Clean(expanded)
		}
	} else if dir, err := DefaultStateDir(); err == nil {
		l.File.Path = filepath.Join(dir, "apptrol.log")
	}

	l.File.MaxSize = defaultMaxSize
	if s := raw.Log.File.MaxSize; s != nil {
		n, err := parseSize(*s)
		if err != nil {
			errs.add("log.file.max_size: %v", err)
		} else {
			l.File.MaxSize = n
		}
	}

	l.File.MaxFiles = defaultMaxFiles
	if n := raw.Log.File.MaxFiles; n != nil {
		l.File.MaxFiles = *n
		if *n < 0 || *n > MaxLogArchives {
			errs.add("log.file.max_files: %d is out of range (0–%d)", *n, MaxLogArchives)
		}
	}
}

// parseControl turns "slider3" into Control{Slider, 3}.
func parseControl(s string) (Control, bool) {
	m := controlPattern.FindStringSubmatch(s)
	if m == nil {
		return Control{}, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < 1 || n > NumColumns {
		return Control{}, false
	}
	kind := Slider
	if m[1] == "knob" {
		kind = Knob
	}
	return Control{Kind: kind, Column: n}, true
}

func sortAssignments(as []Assignment) {
	sort.Slice(as, func(i, j int) bool {
		if as[i].Control.Kind != as[j].Control.Kind {
			return as[i].Control.Kind < as[j].Control.Kind
		}
		return as[i].Control.Column < as[j].Control.Column
	})
}

// parseSize parses "10MB", "512KB", "1GB" or a plain number of bytes (1 KB = 1024 B).
func parseSize(s string) (int64, error) {
	m := sizePattern.FindStringSubmatch(strings.ToUpper(s))
	if m == nil {
		return 0, fmt.Errorf("%q is not a size (examples: 512KB, 10MB, 1GB)", s)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is too large", s)
	}
	mult := map[string]int64{"": 1, "B": 1, "KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30}[m[2]]
	if n > (1<<40)/mult {
		return 0, fmt.Errorf("%q is too large (maximum 1024GB)", s)
	}
	size := n * mult
	if size < 1<<10 {
		return 0, fmt.Errorf("%q is too small (minimum 1KB)", s)
	}
	return size, nil
}

func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot expand ~: %w", err)
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
}

var typeErrorPattern = regexp.MustCompile(`line (\d+) \(last key "([^"]+)"\): incompatible types: TOML value has type (\w+); destination has type (\w+)`)

// osdTableMismatchPattern matches the decoder's error for "osd = false": a
// single value where the [osd] table belongs. The struct name in the error is
// Go internals, so tomlError replaces it with a hint (OSD-05).
var osdTableMismatchPattern = regexp.MustCompile(`line (\d+) \(last key "([^"]+)"\): type mismatch for struct \{ Enabled \*bool .*: expected table but found \w+`)

// tomlError turns a TOML syntax or type error into a one-line message with its position.
func tomlError(err error) string {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		return fmt.Sprintf("line %d, column %d: %s", pe.Position.Line, pe.Position.Col, pe.Message)
	}
	// "osd = false" is an easy mistake for an on/off setting; name the table
	// to write instead of showing the Go struct (OSD-05).
	if m := osdTableMismatchPattern.FindStringSubmatch(err.Error()); m != nil && strings.EqualFold(m[2], "osd") {
		return fmt.Sprintf("line %s: %s: write a table [osd] with enabled = true or false", m[1], m[2])
	}
	if m := typeErrorPattern.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Sprintf("line %s: %s: expected %s, found %s", m[1], m[2], describeGoType(m[4]), describeTOMLType(m[3]))
	}
	return strings.TrimPrefix(err.Error(), "toml: ")
}

func describeGoType(t string) string {
	switch t {
	case "slice":
		return `a list, like ["a", "b"]`
	case "string":
		return "text in quotes"
	case "int", "int64", "integer":
		return "a whole number"
	case "struct", "map":
		return "a table ([section])"
	case "table":
		return `a table in braces, e.g. { mode = "mute" }`
	}
	return t
}

func describeTOMLType(t string) string {
	switch t {
	case "string":
		return "text"
	case "integer", "int64":
		return "a number"
	case "array", "slice":
		return "a list"
	case "table", "map":
		return "a table"
	}
	return t
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func orList(items []string) string { return joinList(items, "or") }

func andList(items []string) string { return joinList(items, "and") }

func joinList(items []string, conjunction string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = strconv.Quote(it)
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " " + conjunction + " " + q[len(q)-1]
}
