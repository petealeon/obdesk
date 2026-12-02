// Package display translates xrandr output into a small state model.
//
// Like the audio package it shells out to the platform tool instead of linking
// X libraries: xrandr is the supported interface for changing RandR layouts,
// and keeping the Go side cgo-free makes it easy to build on OpenBSD.
package display

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Placement values stored per output. The internal panel only uses on/off;
// every other output additionally supports the four positions and mirror.
const (
	PosOn     = "on"
	PosOff    = "off"
	PosLeft   = "left"
	PosRight  = "right"
	PosAbove  = "above"
	PosMirror = "mirror"
)

const (
	// maxRestoreTries bounds automatic layout reassertion. A configuration
	// the X server keeps rejecting must not turn into an endless loop.
	maxRestoreTries = 3
	restoreCooldown = 10 * time.Second
)

// Mode is one advertised output mode.
type Mode struct {
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	Rate       float64 `json:"rate"`
	Interlaced bool    `json:"interlaced,omitempty"`
	Preferred  bool    `json:"preferred,omitempty"`
	Current    bool    `json:"current,omitempty"`
}

// Output is one connected RandR output.
type Output struct {
	Name             string      `json:"name"`
	Connected        bool        `json:"connected"`
	Enabled          bool        `json:"enabled"`
	Primary          bool        `json:"primary"`
	X                int         `json:"x"`
	Y                int         `json:"y"`
	Width            int         `json:"width"`
	Height           int         `json:"height"`
	PhysicalWidthMM  int         `json:"physical_width_mm,omitempty"`
	PhysicalHeightMM int         `json:"physical_height_mm,omitempty"`
	Modes            []Mode      `json:"modes,omitempty"`
	Position         string      `json:"position"`
	ModePref         *ModeChoice `json:"mode_preference,omitempty"`
}

// ModeChoice is a resolution and refresh rate, either chosen by the user or
// generated from the mode buckets.
type ModeChoice struct {
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Rate   float64  `json:"rate"`
	Tags   []string `json:"tags,omitempty"`
}

// State is the snapshot consumed by the menu.
type State struct {
	Outputs      []Output  `json:"outputs"`
	ScreenWidth  int       `json:"screen_width"`
	ScreenHeight int       `json:"screen_height"`
	Base         string    `json:"base,omitempty"`
	Internal     string    `json:"internal,omitempty"`
	Err          string    `json:"error,omitempty"`
	Updated      time.Time `json:"updated"`
}

// Preference is the remembered placement and mode for one output. Preferences
// are kept for disconnected outputs too, so a docked display returns to the
// same layout when it is plugged back in.
type Preference struct {
	Position string      `json:"position,omitempty"`
	Mode     *ModeChoice `json:"mode,omitempty"`
}

// Provider owns the current display state.
type Provider struct {
	mu      sync.RWMutex
	opMu    sync.Mutex
	state   State
	prefs   map[string]Preference
	seeded  bool
	restore int
	lastTry time.Time
}

// New returns a provider with preferences loaded from ~/.obdesk/display.json.
func New() *Provider {
	p := &Provider{
		prefs: map[string]Preference{},
	}
	p.loadPrefs()
	return p
}

// State returns a copy of the current snapshot.
func (p *Provider) State() State {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return copyState(p.state)
}

func copyState(s State) State {
	out := s
	out.Outputs = append([]Output(nil), s.Outputs...)
	for i := range out.Outputs {
		out.Outputs[i].Modes = append([]Mode(nil), s.Outputs[i].Modes...)
		if s.Outputs[i].ModePref != nil {
			m := *s.Outputs[i].ModePref
			out.Outputs[i].ModePref = &m
		}
	}
	return out
}

// Refresh re-reads xrandr and reconciles the remembered layout when needed.
// There is deliberately no background poller: xrandr queries can stall X on
// OpenBSD, so besides the one startup query the daemon refreshes only when the
// user opens the display menu or issues a display command.
func (p *Provider) Refresh() error {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	return p.refreshLocked()
}

func (p *Provider) refreshLocked() error {
	raw, err := run("xrandr", "--query")
	if err != nil {
		p.setErr(err.Error())
		return err
	}
	outputs, sw, sh, err := parseQuery(raw)
	if err != nil {
		p.setErr(err.Error())
		return err
	}

	s := State{
		Outputs:      connected(outputs),
		ScreenWidth:  sw,
		ScreenHeight: sh,
		Updated:      time.Now(),
	}
	p.decorate(&s)

	if !p.seeded {
		p.seeded = true
		changed := p.seedPrefs(&s)
		// A remembered laptop-off is session-only. Restarting the daemon must
		// not leave the laptop panel dark when the external display is idle.
		if p.ensureInternalOn(&s) {
			changed = true
		}
		if changed {
			p.savePrefsLocked()
			p.decorate(&s)
		}
	}
	// If the laptop was turned off but no connected external can take over,
	// bring it back. This covers an unplugged or disabled TV.
	if p.restoreInternalIfNoTakeover(&s) {
		p.savePrefsLocked()
		p.decorate(&s)
	}

	// A remembered layout is reasserted when the daemon starts and whenever
	// a previously seen output is plugged back in. The attempt counter and
	// cooldown keep a rejected configuration from looping forever.
	if p.hasEnabledPref() {
		if err := p.reconcileLocked(&s); err != nil {
			s.Err = err.Error()
		}
	} else {
		p.resetRestore()
	}

	p.mu.Lock()
	p.state = s
	p.mu.Unlock()
	return nil
}

// decorate fills the preference-derived fields of outputs that xrandr cannot
// report: the remembered placement and chosen mode.
func (p *Provider) decorate(s *State) {
	s.Base = ""
	s.Internal = ""
	for i := range s.Outputs {
		if s.Internal == "" && IsInternal(s.Outputs[i].Name) {
			s.Internal = s.Outputs[i].Name
		}
	}
	if base, ok := baseOutput(s.Outputs); ok {
		s.Base = base
	}
	base, _ := findOutput(s.Outputs, s.Base)
	for i := range s.Outputs {
		o := &s.Outputs[i]
		pref := p.prefs[o.Name]
		o.ModePref = pref.Mode
		if IsInternal(o.Name) {
			if o.Enabled {
				o.Position = PosOn
			} else {
				o.Position = PosOff
			}
			continue
		}
		if o.Enabled {
			o.Position = derivePosition(*o, base)
			continue
		}
		// A disabled output is off; its remembered position only takes over
		// when it is enabled again.
		o.Position = PosOff
	}
}

// seedPrefs records the current layout for outputs that have no preference yet.
// Disabled outputs are left out on purpose: a monitor seen for the first time
// stays off until the user places it.
func (p *Provider) seedPrefs(s *State) bool {
	changed := false
	for _, o := range s.Outputs {
		if _, ok := p.prefs[o.Name]; ok {
			continue
		}
		if !o.Enabled {
			continue
		}
		pref := Preference{}
		if IsInternal(o.Name) {
			pref.Position = PosOn
		} else {
			pos := derivePosition(o, mustBase(s))
			if pos == PosOn || pos == "" {
				pos = PosRight
			}
			pref.Position = pos
		}
		if m, ok := CurrentMode(o); ok {
			pref.Mode = &ModeChoice{Width: m.Width, Height: m.Height, Rate: m.Rate}
		}
		p.prefs[o.Name] = pref
		changed = true
	}
	return changed
}

func mustBase(s *State) Output {
	base, _ := findOutput(s.Outputs, s.Base)
	return base
}

// ensureInternalOn forces the built-in panel on during the first refresh of a
// daemon session. A remembered laptop-off must not survive a restart: an
// external display can be connected but idle, which would leave no usable
// screen.
func (p *Provider) ensureInternalOn(s *State) bool {
	if s.Internal == "" {
		return false
	}
	pref := p.prefs[s.Internal]
	if pref.Position == PosOn {
		return false
	}
	pref.Position = PosOn
	p.prefs[s.Internal] = pref
	return true
}

// restoreInternalIfNoTakeover turns the laptop panel back on when it was
// remembered off but no connected external output can take over as the base.
// This handles an unplugged or disabled TV during the same daemon session.
func (p *Provider) restoreInternalIfNoTakeover(s *State) bool {
	if s.Internal == "" || p.prefs[s.Internal].Position != PosOff {
		return false
	}
	if _, ok := takeoverOutput(*s, s.Internal); ok {
		return false
	}
	pref := p.prefs[s.Internal]
	pref.Position = PosOn
	p.prefs[s.Internal] = pref
	return true
}

// reconcileLocked applies the remembered layout if it differs from what
// xrandr reports. A successful apply is followed by a fresh query so the
// snapshot reflects the server's real geometry.
func (p *Provider) reconcileLocked(s *State) error {
	layout, err := buildLayout(*s, p.prefs)
	if err != nil {
		return err
	}
	if layoutMatches(*s, layout) {
		p.resetRestore()
		return nil
	}
	if !p.claimRestore() {
		return nil
	}
	if _, err := run(xrandrArgs(layout)...); err != nil {
		return err
	}
	raw, err := run("xrandr", "--query")
	if err != nil {
		return err
	}
	outputs, sw, sh, err := parseQuery(raw)
	if err != nil {
		return err
	}
	*s = State{
		Outputs:      connected(outputs),
		ScreenWidth:  sw,
		ScreenHeight: sh,
		Updated:      time.Now(),
	}
	p.decorate(s)
	if layoutMatches(*s, layout) {
		p.resetRestore()
	}
	return nil
}

func (p *Provider) hasEnabledPref() bool {
	for name, pref := range p.prefs {
		if enabledPreference(name, pref.Position) {
			return true
		}
	}
	return false
}

func enabledPreference(name, pos string) bool {
	if IsInternal(name) {
		return pos == PosOn
	}
	switch pos {
	case PosLeft, PosRight, PosAbove, PosMirror:
		return true
	}
	return false
}

func (p *Provider) claimRestore() bool {
	now := time.Now()
	if p.restore >= maxRestoreTries {
		return false
	}
	if p.restore > 0 && now.Sub(p.lastTry) < restoreCooldown {
		return false
	}
	p.restore++
	p.lastTry = now
	return true
}

func (p *Provider) resetRestore() {
	p.restore = 0
	p.lastTry = time.Time{}
}

func (p *Provider) setErr(msg string) {
	p.mu.Lock()
	p.state.Err = msg
	p.state.Updated = time.Now()
	p.mu.Unlock()
}

// SetPosition changes one output's placement. Selecting a position enables the
// output; there is no separate on action.
func (p *Provider) SetPosition(name, pos string) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	s := p.State()
	if err := validatePosition(s, name, pos); err != nil {
		return err
	}
	old, had := p.prefs[name]
	pref := old
	pref.Position = pos
	p.prefs[name] = pref
	p.resetRestore()

	if err := p.applyPrefsLocked(s); err != nil {
		if had {
			p.prefs[name] = old
		} else {
			delete(p.prefs, name)
		}
		_ = p.applyPrefsLocked(s)
		_ = p.refreshLocked()
		return err
	}
	p.savePrefsLocked()
	return p.refreshLocked()
}

// SetMode changes one output's resolution and refresh rate. An output that is
// currently off only records the preference; it keeps its placement.
func (p *Provider) SetMode(name string, width, height int, rate float64) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	s := p.State()
	o, ok := findOutput(s.Outputs, name)
	if !ok {
		return fmt.Errorf("%s is not connected", name)
	}
	mode, ok := selectMode(o, width, height, rate)
	if !ok {
		return fmt.Errorf("%s has no usable %dx%d mode", name, width, height)
	}
	if o.Enabled && o.Position == PosMirror {
		return fmt.Errorf("%s mirrors %s; change the base resolution instead", name, s.Base)
	}

	old, had := p.prefs[name]
	pref := old
	pref.Mode = &ModeChoice{Width: mode.Width, Height: mode.Height, Rate: mode.Rate}
	p.prefs[name] = pref
	p.resetRestore()

	if err := p.applyPrefsLocked(s); err != nil {
		if had {
			p.prefs[name] = old
		} else {
			delete(p.prefs, name)
		}
		_ = p.applyPrefsLocked(s)
		_ = p.refreshLocked()
		return err
	}
	p.savePrefsLocked()
	return p.refreshLocked()
}

func (p *Provider) applyPrefsLocked(s State) error {
	layout, err := buildLayout(s, p.prefs)
	if err != nil {
		return err
	}
	if layoutMatches(s, layout) {
		return nil
	}
	_, err = run(xrandrArgs(layout)...)
	return err
}

// Apply handles the action string emitted by the display menu.
func (p *Provider) Apply(action string) error {
	if action == "" || action == "none" || action == "act:none" {
		return nil
	}
	parts := strings.Split(action, ":")
	if len(parts) > 0 && parts[0] == "act" {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return fmt.Errorf("invalid action %q", action)
	}
	switch parts[0] {
	case "pos":
		if len(parts) != 3 {
			return fmt.Errorf("invalid position action %q", action)
		}
		return p.SetPosition(parts[1], parts[2])
	case "mode":
		if len(parts) != 3 && len(parts) != 4 {
			return fmt.Errorf("invalid mode action %q", action)
		}
		w, h, err := ParseSize(parts[2])
		if err != nil {
			return fmt.Errorf("invalid mode action %q: %w", action, err)
		}
		rate := 0.0
		if len(parts) == 4 {
			rate, err = strconv.ParseFloat(parts[3], 64)
			if err != nil {
				return fmt.Errorf("invalid rate in %q", action)
			}
		}
		return p.SetMode(parts[1], w, h, rate)
	case "refresh":
		return p.Refresh()
	default:
		return fmt.Errorf("unknown display action %q", action)
	}
}

func validatePosition(s State, name, pos string) error {
	o, ok := findOutput(s.Outputs, name)
	if !ok {
		return fmt.Errorf("%s is not connected", name)
	}
	if IsInternal(name) {
		if pos != PosOn && pos != PosOff {
			return fmt.Errorf("position for %s must be on or off", name)
		}
	} else {
		switch pos {
		case PosOff, PosLeft, PosRight, PosAbove, PosMirror:
		default:
			return fmt.Errorf("unknown position %q for %s", pos, name)
		}
	}
	if pos == PosMirror && name == s.Base {
		return fmt.Errorf("%s is the base display", name)
	}
	if pos == PosOff && o.Enabled {
		if msg := TurnOffBlocker(s, name); msg != "" {
			return fmt.Errorf("cannot turn off %s: %s", name, msg)
		}
	}
	// A base external output has no position while the internal panel is off.
	// Re-enable the internal panel to place it again.
	if !IsInternal(name) && name == s.Base && !IsInternal(s.Base) &&
		pos != PosOff && pos != PosOn {
		return fmt.Errorf("%s is the base display while the internal panel is off", name)
	}
	return nil
}

// TurnOffBlocker explains why name cannot be switched off right now. An empty
// string means the output can be turned off: either it is already off, or
// another output is on and can take over as the base display.
func TurnOffBlocker(s State, name string) string {
	o, ok := findOutput(s.Outputs, name)
	if !ok {
		return "not connected"
	}
	if !o.Enabled {
		return ""
	}
	if _, ok := takeoverOutput(s, name); ok {
		return ""
	}
	if IsInternal(name) {
		return "no external display is on and usable"
	}
	return "no other display is on and usable"
}

// takeoverOutput returns an enabled output that is currently displaying and
// has a usable mode, so it can become the new base.
func takeoverOutput(s State, name string) (Output, bool) {
	for _, o := range s.Outputs {
		if o.Name == name || !o.Connected || !o.Enabled {
			continue
		}
		if _, ok := CurrentMode(o); !ok {
			continue
		}
		if _, ok := bestMode(o); !ok {
			continue
		}
		return o, true
	}
	return Output{}, false
}

// ---------------------------------------------------------------------------
// xrandr --query parser

var (
	screenRE   = regexp.MustCompile(`^Screen \d+:.*current (\d+) x (\d+)`)
	outputRE   = regexp.MustCompile(`^(\S+)\s+(connected|disconnected|unknown connection)\b(.*)$`)
	geometryRE = regexp.MustCompile(`(\d+)x(\d+)\+(-?\d+)\+(-?\d+)`)
	physicalRE = regexp.MustCompile(`(\d+)mm x (\d+)mm`)
	modeLineRE = regexp.MustCompile(`^\s+(\d+)x(\d+)(i?)\s+(.*)$`)
	rateRE     = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([*+]+)?$`)
)

func parseQuery(text string) ([]Output, int, int, error) {
	var (
		outputs []Output
		sw, sh  int
		cur     *Output
	)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Screen ") {
			if m := screenRE.FindStringSubmatch(line); m != nil {
				sw, _ = strconv.Atoi(m[1])
				sh, _ = strconv.Atoi(m[2])
			}
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			cur = nil
			m := outputRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			o := Output{Name: m[1], Connected: m[2] == "connected"}
			rest := m[3]
			for _, f := range strings.Fields(rest) {
				if f == "primary" {
					o.Primary = true
				}
			}
			if g := geometryRE.FindStringSubmatch(rest); g != nil {
				o.Enabled = true
				o.Width, _ = strconv.Atoi(g[1])
				o.Height, _ = strconv.Atoi(g[2])
				o.X, _ = strconv.Atoi(g[3])
				o.Y, _ = strconv.Atoi(g[4])
			}
			if p := physicalRE.FindStringSubmatch(rest); p != nil {
				o.PhysicalWidthMM, _ = strconv.Atoi(p[1])
				o.PhysicalHeightMM, _ = strconv.Atoi(p[2])
			}
			outputs = append(outputs, o)
			cur = &outputs[len(outputs)-1]
			continue
		}
		if cur == nil {
			continue
		}
		m := modeLineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		interlaced := m[3] == "i"
		last := -1
		for _, tok := range strings.Fields(m[4]) {
			// xrandr prints flags either attached to the rate ("60.01*+")
			// or as a separate token after it ("60.00 +").
			if isFlags(tok) {
				if last >= 0 {
					cur.Modes[last].Current = cur.Modes[last].Current || strings.Contains(tok, "*")
					cur.Modes[last].Preferred = cur.Modes[last].Preferred || strings.Contains(tok, "+")
					if cur.Modes[last].Current {
						cur.Enabled = true
					}
				}
				continue
			}
			rm := rateRE.FindStringSubmatch(tok)
			if rm == nil {
				continue
			}
			rate, err := strconv.ParseFloat(rm[1], 64)
			if err != nil {
				continue
			}
			mode := Mode{
				Width:      w,
				Height:     h,
				Rate:       rate,
				Interlaced: interlaced,
				Current:    strings.Contains(rm[2], "*"),
				Preferred:  strings.Contains(rm[2], "+"),
			}
			cur.Modes = append(cur.Modes, mode)
			last = len(cur.Modes) - 1
			if mode.Current {
				cur.Enabled = true
			}
		}
	}
	if len(outputs) == 0 {
		return nil, 0, 0, errors.New("xrandr reported no outputs")
	}
	if sw == 0 || sh == 0 {
		sw, sh = boundingSize(outputs)
	}
	return outputs, sw, sh, nil
}

func isFlags(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if r != '*' && r != '+' {
			return false
		}
	}
	return true
}

func boundingSize(outputs []Output) (int, int) {
	var w, h int
	for _, o := range outputs {
		if !o.Enabled {
			continue
		}
		if o.X+o.Width > w {
			w = o.X + o.Width
		}
		if o.Y+o.Height > h {
			h = o.Y + o.Height
		}
	}
	return w, h
}

// ---------------------------------------------------------------------------
// Modes and menu choices

// IsInternal reports whether an output name looks like a built-in panel.
func IsInternal(name string) bool {
	for _, prefix := range []string{"eDP", "LVDS", "DSI"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// Internal returns the built-in panel from a state, if one is present.
func Internal(s State) (Output, bool) {
	return findOutput(s.Outputs, s.Internal)
}

func findOutput(outputs []Output, name string) (Output, bool) {
	if name == "" {
		return Output{}, false
	}
	for _, o := range outputs {
		if o.Name == name {
			return o, true
		}
	}
	return Output{}, false
}

func connected(outputs []Output) []Output {
	out := make([]Output, 0, len(outputs))
	for _, o := range outputs {
		if o.Connected {
			out = append(out, o)
		}
	}
	return out
}

func baseOutput(outputs []Output) (string, bool) {
	for _, o := range outputs {
		if o.Enabled && IsInternal(o.Name) {
			return o.Name, true
		}
	}
	for _, o := range outputs {
		if o.Enabled {
			return o.Name, true
		}
	}
	return "", false
}

func derivePosition(o, base Output) string {
	if base.Name == "" {
		return PosOff
	}
	if o.Name == base.Name {
		return PosOn
	}
	if o.Width == base.Width && o.Height == base.Height &&
		o.X == base.X && o.Y == base.Y {
		return PosMirror
	}
	if o.X+o.Width <= base.X {
		return PosLeft
	}
	if o.X >= base.X+base.Width {
		return PosRight
	}
	if o.Y < base.Y {
		return PosAbove
	}
	return PosRight
}

func preferredMode(o Output) (Mode, bool) {
	for _, m := range o.Modes {
		if m.Preferred && !m.Interlaced {
			return m, true
		}
	}
	return bestMode(o)
}

func bestMode(o Output) (Mode, bool) {
	var best Mode
	found := false
	for _, m := range o.Modes {
		if m.Interlaced {
			continue
		}
		if !found || m.Width*m.Height > best.Width*best.Height ||
			(m.Width*m.Height == best.Width*best.Height && m.Rate > best.Rate) {
			best = m
			found = true
		}
	}
	if !found {
		return Mode{}, false
	}
	return best, true
}

// CurrentMode returns the mode xrandr marks as active, or the first mode
// matching the output geometry.
func CurrentMode(o Output) (Mode, bool) {
	for _, m := range o.Modes {
		if m.Current && !m.Interlaced {
			return m, true
		}
	}
	for _, m := range o.Modes {
		if !m.Interlaced && m.Width == o.Width && m.Height == o.Height {
			return m, true
		}
	}
	return Mode{}, false
}

func chooseMode(o Output, pref *ModeChoice) (Mode, bool) {
	if pref != nil {
		if m, ok := nearestMode(o, pref.Width, pref.Height, pref.Rate); ok {
			return m, true
		}
	}
	return preferredMode(o)
}

func nearestMode(o Output, w, h int, rate float64) (Mode, bool) {
	var best Mode
	found := false
	delta := 0.0
	for _, m := range o.Modes {
		if m.Interlaced || m.Width != w || m.Height != h {
			continue
		}
		d := abs(m.Rate - rate)
		if !found || d < delta {
			best = m
			delta = d
			found = true
		}
	}
	return best, found
}

func selectMode(o Output, w, h int, rate float64) (Mode, bool) {
	if rate > 0 {
		m, ok := nearestMode(o, w, h, rate)
		if !ok || abs(m.Rate-rate) > 2 {
			return Mode{}, false
		}
		return m, true
	}
	var candidates []Mode
	for _, m := range o.Modes {
		if !m.Interlaced && m.Width == w && m.Height == h {
			candidates = append(candidates, m)
		}
	}
	return bestRate(candidates)
}

// bestRate prefers 60 Hz and otherwise the highest advertised rate.
func bestRate(modes []Mode) (Mode, bool) {
	if len(modes) == 0 {
		return Mode{}, false
	}
	best := modes[0]
	bestDelta := abs(best.Rate - 60)
	near60 := bestDelta <= 1
	for _, m := range modes[1:] {
		d := abs(m.Rate - 60)
		if near60 {
			if d <= 1 && d < bestDelta {
				best, bestDelta = m, d
			}
			continue
		}
		if d <= 1 {
			best, bestDelta = m, d
			near60 = true
			continue
		}
		if m.Rate > best.Rate {
			best = m
		}
	}
	return best, true
}

type bucket struct {
	width  int
	height int
	tag    string
}

var modeBuckets = []bucket{
	{3840, 2160, "4K"},
	{4096, 2160, "4K"},
	{2560, 1440, "1440p"},
	{1920, 1080, "1080p"},
	{1280, 720, "720p"},
}

// Choices returns the resolution rows for an output: native/preferred, the
// common video buckets it advertises, and its current mode if that is not
// already covered.
func Choices(o Output) []ModeChoice {
	var rows []ModeChoice
	bySize := map[[2]int]int{}
	exact := map[[3]int]int{}

	add := func(m Mode, tag string, merge bool) {
		size := [2]int{m.Width, m.Height}
		key := [3]int{m.Width, m.Height, int(m.Rate*100 + 0.5)}
		if merge {
			if i, ok := bySize[size]; ok {
				rows[i].Tags = appendUnique(rows[i].Tags, tag)
				return
			}
		} else if i, ok := exact[key]; ok {
			rows[i].Tags = appendUnique(rows[i].Tags, tag)
			return
		}
		rows = append(rows, ModeChoice{
			Width: m.Width, Height: m.Height, Rate: m.Rate, Tags: []string{tag},
		})
		i := len(rows) - 1
		exact[key] = i
		if _, ok := bySize[size]; !ok {
			bySize[size] = i
		}
	}

	if native, ok := preferredMode(o); ok {
		add(native, "native", true)
	}
	seenTag := map[string]bool{}
	for _, b := range modeBuckets {
		if seenTag[b.tag] {
			continue
		}
		modes := modesAt(o, b.width, b.height)
		m, ok := bestRate(modes)
		if !ok {
			continue
		}
		seenTag[b.tag] = true
		add(m, b.tag, true)
	}
	if cur, ok := CurrentMode(o); ok {
		add(cur, "current", false)
	}
	return rows
}

func modesAt(o Output, w, h int) []Mode {
	var out []Mode
	for _, m := range o.Modes {
		if !m.Interlaced && m.Width == w && m.Height == h {
			out = append(out, m)
		}
	}
	return out
}

func appendUnique(tags []string, tag string) []string {
	for _, t := range tags {
		if t == tag {
			return tags
		}
	}
	return append(tags, tag)
}

// RateLabel formats a rate for a menu label, e.g. 60 or 29.97.
func RateLabel(rate float64) string {
	s := strconv.FormatFloat(rate, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

// RateArg formats a rate for an action string or xrandr argument.
func RateArg(rate float64) string {
	s := strconv.FormatFloat(rate, 'f', 2, 64)
	return s
}

// ModeLabel returns the menu label for a resolution choice.
func (c ModeChoice) Label() string {
	label := fmt.Sprintf("%dx%d %sHz", c.Width, c.Height, RateLabel(c.Rate))
	if len(c.Tags) > 0 {
		label += " (" + strings.Join(c.Tags, ", ") + ")"
	}
	return label
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// ---------------------------------------------------------------------------
// Layout builder

// Layout is the full desired output configuration.
type Layout struct {
	Base    string
	Outputs []Placed
}

// Placed is one output in a desired layout.
type Placed struct {
	Name    string
	Mode    Mode
	X       int
	Y       int
	Primary bool
	Mirror  bool
	Off     bool
}

type rect struct {
	x, y, w, h int
}

func buildLayout(s State, prefs map[string]Preference) (Layout, error) {
	if len(s.Outputs) == 0 {
		return Layout{}, errors.New("no connected displays")
	}
	byName := map[string]Output{}
	for _, o := range s.Outputs {
		byName[o.Name] = o
	}

	internal := s.Internal
	enabled := map[string]bool{}
	for _, o := range s.Outputs {
		pref := prefs[o.Name]
		if IsInternal(o.Name) {
			enabled[o.Name] = pref.Position != PosOff
			continue
		}
		switch pref.Position {
		case PosLeft, PosRight, PosAbove, PosMirror:
			enabled[o.Name] = true
		}
	}
	// A remembered placement is useless when the output reports no mode it
	// can actually display. Drop those before choosing a base, so a bad
	// external preference cannot take the desktop down with it.
	usable := func(name string) bool {
		o, ok := byName[name]
		if !ok {
			return false
		}
		_, ok = chooseMode(o, prefs[name].Mode)
		return ok
	}
	for _, o := range s.Outputs {
		if enabled[o.Name] && !usable(o.Name) {
			enabled[o.Name] = false
		}
	}

	// Never leave the desktop with no output.
	if !anyEnabled(enabled) {
		if internal != "" && usable(internal) {
			enabled[internal] = true
		} else {
			for _, o := range s.Outputs {
				if usable(o.Name) {
					enabled[o.Name] = true
					break
				}
			}
		}
	}
	if !anyEnabled(enabled) {
		return Layout{}, errors.New("no display reports a usable mode")
	}

	base := ""
	if internal != "" && enabled[internal] {
		base = internal
	}
	if base == "" {
		for _, o := range s.Outputs {
			if enabled[o.Name] {
				base = o.Name
				break
			}
		}
	}
	baseOut := byName[base]
	baseMode, ok := chooseMode(baseOut, prefs[base].Mode)
	if !ok {
		return Layout{}, fmt.Errorf("%s reports no usable mode", base)
	}

	var mirrorOutputs []Output
	for _, o := range s.Outputs {
		if o.Name != base && enabled[o.Name] && prefs[o.Name].Position == PosMirror {
			mirrorOutputs = append(mirrorOutputs, o)
		}
	}
	if len(mirrorOutputs) > 0 {
		baseMode, ok = mirrorMode(baseOut, mirrorOutputs, baseMode)
		if !ok {
			return Layout{}, fmt.Errorf("%s has no mode shared with %s", base, mirrorNames(mirrorOutputs))
		}
	}

	placed := map[string]Placed{
		base: {Name: base, Mode: baseMode, Primary: true},
	}
	minX, minY := 0, 0
	maxX := baseMode.Width
	for _, o := range s.Outputs {
		if o.Name == base || !enabled[o.Name] {
			continue
		}
		pos := prefs[o.Name].Position
		if pos == PosMirror {
			placed[o.Name] = Placed{Name: o.Name, Mode: baseMode, Mirror: true}
			continue
		}
		m, ok := chooseMode(o, prefs[o.Name].Mode)
		if !ok {
			return Layout{}, fmt.Errorf("%s reports no usable mode", o.Name)
		}
		switch pos {
		case PosLeft:
			p := Placed{Name: o.Name, Mode: m, X: minX - m.Width, Y: 0}
			placed[o.Name] = p
			minX = p.X
		case PosRight:
			p := Placed{Name: o.Name, Mode: m, X: maxX, Y: 0}
			placed[o.Name] = p
			maxX = p.X + m.Width
		case PosAbove:
			p := Placed{Name: o.Name, Mode: m, X: 0, Y: minY - m.Height}
			placed[o.Name] = p
			minY = p.Y
		}
	}

	// Normalize so every position is inside the framebuffer.
	for name, p := range placed {
		p.X -= minX
		p.Y -= minY
		placed[name] = p
	}
	basePlaced := placed[base]
	for name, p := range placed {
		if p.Mirror {
			p.X, p.Y = basePlaced.X, basePlaced.Y
			placed[name] = p
		}
	}

	layout := Layout{Base: base}
	layout.Outputs = append(layout.Outputs, placed[base])
	for _, o := range s.Outputs {
		if o.Name != base && enabled[o.Name] {
			layout.Outputs = append(layout.Outputs, placed[o.Name])
		}
	}
	for _, o := range s.Outputs {
		if !enabled[o.Name] {
			layout.Outputs = append(layout.Outputs, Placed{Name: o.Name, Off: true})
		}
	}
	return layout, nil
}

func anyEnabled(enabled map[string]bool) bool {
	for _, v := range enabled {
		if v {
			return true
		}
	}
	return false
}

func mirrorNames(outputs []Output) string {
	names := make([]string, 0, len(outputs))
	for _, o := range outputs {
		names = append(names, o.Name)
	}
	return strings.Join(names, ", ")
}

// mirrorMode picks a mode that every mirrored output advertises, preferring
// the base output's own choice and then the largest resolution.
func mirrorMode(base Output, mirrors []Output, preferred Mode) (Mode, bool) {
	candidates := append([]Mode(nil), base.Modes...)
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if betterMirrorCandidate(candidates[j], candidates[i], preferred) {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}
	for _, c := range candidates {
		if c.Interlaced {
			continue
		}
		if sameMode(c, preferred) {
			if commonWithAll(c, mirrors) {
				return c, true
			}
		}
	}
	for _, c := range candidates {
		if c.Interlaced {
			continue
		}
		if commonWithAll(c, mirrors) {
			return c, true
		}
	}
	return Mode{}, false
}

func betterMirrorCandidate(a, b, preferred Mode) bool {
	if sameMode(a, preferred) != sameMode(b, preferred) {
		return sameMode(a, preferred)
	}
	aa := a.Width * a.Height
	ab := b.Width * b.Height
	if aa != ab {
		return aa > ab
	}
	return a.Rate > b.Rate
}

func sameMode(a, b Mode) bool {
	return a.Width == b.Width && a.Height == b.Height && abs(a.Rate-b.Rate) <= 0.5
}

func commonWithAll(c Mode, outputs []Output) bool {
	for _, o := range outputs {
		found := false
		for _, m := range o.Modes {
			if !m.Interlaced && sameMode(m, c) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func layoutMatches(s State, layout Layout) bool {
	byName := map[string]Output{}
	for _, o := range s.Outputs {
		byName[o.Name] = o
	}
	for _, p := range layout.Outputs {
		o, ok := byName[p.Name]
		if !ok {
			return false
		}
		if p.Off {
			if o.Enabled {
				return false
			}
			continue
		}
		if !o.Enabled {
			return false
		}
		cur, ok := CurrentMode(o)
		if !ok || cur.Width != p.Mode.Width || cur.Height != p.Mode.Height ||
			abs(cur.Rate-p.Mode.Rate) > 0.5 {
			return false
		}
		if o.X != p.X || o.Y != p.Y {
			return false
		}
		if p.Primary != o.Primary {
			return false
		}
	}
	return true
}

func xrandrArgs(layout Layout) []string {
	args := []string{"xrandr"}
	for _, p := range layout.Outputs {
		args = append(args, "--output", p.Name)
		if p.Off {
			args = append(args, "--off")
			continue
		}
		args = append(args, "--mode", fmt.Sprintf("%dx%d", p.Mode.Width, p.Mode.Height))
		args = append(args, "--rate", RateArg(p.Mode.Rate))
		if p.Mirror {
			args = append(args, "--same-as", layout.Base)
		} else {
			args = append(args, "--pos", fmt.Sprintf("%dx%d", p.X, p.Y))
		}
		if p.Primary {
			args = append(args, "--primary")
		}
	}
	return args
}

// ---------------------------------------------------------------------------
// Preferences

func prefsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".obdesk", "display.json"), nil
}

func (p *Provider) loadPrefs() {
	path, err := prefsPath()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var prefs map[string]Preference
	if err := json.Unmarshal(data, &prefs); err != nil || prefs == nil {
		return
	}
	for name, pref := range prefs {
		if !validPosition(name, pref.Position) {
			pref.Position = PosOff
		}
		if pref.Mode != nil && (pref.Mode.Width <= 0 || pref.Mode.Height <= 0) {
			pref.Mode = nil
		}
		prefs[name] = pref
	}
	p.prefs = prefs
}

func validPosition(name, pos string) bool {
	if IsInternal(name) {
		return pos == PosOn || pos == PosOff
	}
	switch pos {
	case PosOff, PosLeft, PosRight, PosAbove, PosMirror:
		return true
	}
	return false
}

func (p *Provider) savePrefsLocked() {
	path, err := prefsPath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		log.Printf("display: create prefs directory: %v", err)
		return
	}
	data, err := json.MarshalIndent(p.prefs, "", "  ")
	if err != nil {
		log.Printf("display: encode preferences: %v", err)
		return
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		log.Printf("display: write preferences: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("display: replace preferences: %v", err)
	}
}

// ParseSize parses a WIDTHxHEIGHT string such as "1920x1080".
func ParseSize(s string) (int, int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("want WIDTHxHEIGHT")
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil || w <= 0 {
		return 0, 0, fmt.Errorf("invalid width")
	}
	h, err := strconv.Atoi(parts[1])
	if err != nil || h <= 0 {
		return 0, 0, fmt.Errorf("invalid height")
	}
	return w, h, nil
}

func run(args ...string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("empty command")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%s: %w", msg, err)
		}
		return "", fmt.Errorf("%s: %w", args[0], err)
	}
	return string(out), nil
}
