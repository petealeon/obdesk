package display

import (
	"strings"
	"testing"
)

const dockedQuery = `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 309mm x 173mm
   1920x1080     60.01*+  60.01  
   1680x1050     60.01  
   1400x1050     60.01  
   1600x900      60.01  
   1280x1024     60.01  
   1400x900      60.01  
   1280x960      60.01  
   1440x810      60.01  
   1368x768      60.01  
   1280x800      60.01  
   1280x720      60.01  
   1024x768      60.01  
   960x720       60.01  
   928x696       60.01  
   896x672       60.01  
   1024x576      60.01  
   960x600       60.01  
   960x540       60.01  
   800x600       60.00  
   840x525       60.01  
   864x486       60.01  
   700x525       60.01  
   800x450       60.01  
   640x512       60.01  
   700x450       60.01  
   640x480       60.00  
   720x405       60.00  
   684x384       60.01  
   640x360       60.00  
   512x384       60.01  
   512x288       60.00  
   480x270       60.00  
   400x300       60.01  
   432x243       60.00  
   320x240       60.00  
   360x202       60.00  
   320x180       60.00  
DP-1 disconnected (normal left inverted right x axis y axis)
HDMI-1 disconnected (normal left inverted right x axis y axis)
DP-2 disconnected (normal left inverted right x axis y axis)
HDMI-2 disconnected (normal left inverted right x axis y axis)
DP-2-1 disconnected (normal left inverted right x axis y axis)
DP-2-2 disconnected (normal left inverted right x axis y axis)
DP-2-3 connected (normal left inverted right x axis y axis)
   1920x1080     60.00 +  50.00    59.94    30.00    25.00    24.00    29.97    23.98  
   3840x2160     30.00    25.00    24.00    29.97    23.98  
   1600x1200     60.00  
   1680x1050     59.88  
   1400x1050     59.95  
   1280x1024     60.02  
   1440x900      59.90  
   1280x960      60.00  
   1280x800      59.91  
   1280x720      60.00    50.00    59.94  
   1024x768      60.00  
   800x600       60.32  
   720x576       50.00  
   720x480       60.00    59.94  
   640x480       60.00    59.94  
`

const undockedQuery = `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 309mm x 173mm
   1920x1080     60.01*+  60.01  
   1280x720      60.01  
DP-1 disconnected (normal left inverted right x axis y axis)
DP-2-3 disconnected (normal left inverted right x axis y axis)
`

func dockedState(t *testing.T) (State, *Provider) {
	t.Helper()
	outputs, sw, sh, err := parseQuery(dockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	p := &Provider{prefs: map[string]Preference{}}
	s := State{Outputs: connected(outputs), ScreenWidth: sw, ScreenHeight: sh}
	p.decorate(&s)
	return s, p
}

func withPrefs(s State, prefs map[string]Preference) State {
	p := &Provider{prefs: prefs}
	p.decorate(&s)
	return s
}

func TestParseDocked(t *testing.T) {
	outputs, sw, sh, err := parseQuery(dockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	if sw != 1920 || sh != 1080 {
		t.Fatalf("screen = %dx%d, want 1920x1080", sw, sh)
	}
	if len(outputs) != 8 {
		t.Fatalf("got %d outputs, want 8", len(outputs))
	}

	edp, ok := findOutput(outputs, "eDP-1")
	if !ok {
		t.Fatal("eDP-1 missing")
	}
	if !edp.Connected || !edp.Enabled || !edp.Primary {
		t.Fatalf("eDP-1 flags = connected:%v enabled:%v primary:%v", edp.Connected, edp.Enabled, edp.Primary)
	}
	if edp.Width != 1920 || edp.Height != 1080 || edp.X != 0 || edp.Y != 0 {
		t.Fatalf("eDP-1 geometry = %dx%d+%d+%d", edp.Width, edp.Height, edp.X, edp.Y)
	}
	cur, ok := CurrentMode(edp)
	if !ok || cur.Width != 1920 || cur.Height != 1080 || !cur.Preferred {
		t.Fatalf("eDP-1 current mode = %#v", cur)
	}

	tv, ok := findOutput(outputs, "DP-2-3")
	if !ok {
		t.Fatal("DP-2-3 missing")
	}
	if !tv.Connected || tv.Enabled || tv.Primary {
		t.Fatalf("DP-2-3 flags = connected:%v enabled:%v primary:%v", tv.Connected, tv.Enabled, tv.Primary)
	}
	if len(tv.Modes) != 30 {
		t.Fatalf("DP-2-3 has %d modes, want 30", len(tv.Modes))
	}
	pref, ok := preferredMode(tv)
	if !ok || pref.Width != 1920 || pref.Height != 1080 || pref.Rate != 60 {
		t.Fatalf("DP-2-3 preferred = %#v", pref)
	}

	if got := connected(outputs); len(got) != 2 {
		t.Fatalf("connected outputs = %d, want 2", len(got))
	}
}

func TestChoicesBuckets(t *testing.T) {
	outputs, _, _, err := parseQuery(dockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	edp, _ := findOutput(outputs, "eDP-1")
	tv, _ := findOutput(outputs, "DP-2-3")

	got := Choices(edp)
	if len(got) != 2 {
		t.Fatalf("eDP-1 choices = %#v", got)
	}
	if got[0].Width != 1920 || got[0].Height != 1080 || got[0].Rate != 60.01 {
		t.Fatalf("eDP-1 native = %#v", got[0])
	}
	if !contains(got[0].Tags, "native") || !contains(got[0].Tags, "1080p") {
		t.Fatalf("eDP-1 native tags = %v", got[0].Tags)
	}
	if got[1].Width != 1280 || got[1].Height != 720 || !contains(got[1].Tags, "720p") {
		t.Fatalf("eDP-1 720p = %#v", got[1])
	}

	got = Choices(tv)
	if len(got) != 3 {
		t.Fatalf("DP-2-3 choices = %#v", got)
	}
	if got[0].Width != 1920 || got[0].Height != 1080 || got[0].Rate != 60 ||
		!contains(got[0].Tags, "native") || !contains(got[0].Tags, "1080p") {
		t.Fatalf("TV native = %#v", got[0])
	}
	if got[1].Width != 3840 || got[1].Height != 2160 || got[1].Rate != 30 ||
		!contains(got[1].Tags, "4K") {
		t.Fatalf("TV 4K = %#v", got[1])
	}
	if got[2].Width != 1280 || got[2].Height != 720 || !contains(got[2].Tags, "720p") {
		t.Fatalf("TV 720p = %#v", got[2])
	}
	if label := got[1].Label(); label != "3840x2160 30Hz (4K)" {
		t.Fatalf("4K label = %q", label)
	}
}

func TestSelectMode(t *testing.T) {
	outputs, _, _, err := parseQuery(dockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	tv, _ := findOutput(outputs, "DP-2-3")

	tests := []struct {
		w, h  int
		rate  float64
		want  float64
		found bool
	}{
		{3840, 2160, 0, 30, true},
		{1920, 1080, 0, 60, true},
		{1920, 1080, 50, 50, true},
		{1280, 720, 0, 60, true},
		{1920, 1080, 75, 0, false},
		{800, 600, 0, 60.32, true},
	}
	for _, tt := range tests {
		m, ok := selectMode(tv, tt.w, tt.h, tt.rate)
		if ok != tt.found {
			t.Fatalf("selectMode(%dx%d@%v) ok = %v, want %v", tt.w, tt.h, tt.rate, ok, tt.found)
		}
		if ok && abs(m.Rate-tt.want) > 0.01 {
			t.Fatalf("selectMode(%dx%d@%v) rate = %v, want %v", tt.w, tt.h, tt.rate, m.Rate, tt.want)
		}
	}
}

func TestBuildLayoutAbove(t *testing.T) {
	s, _ := dockedState(t)
	prefs := map[string]Preference{
		"eDP-1":  {Position: PosOn, Mode: &ModeChoice{1920, 1080, 60.01, nil}},
		"DP-2-3": {Position: PosAbove, Mode: &ModeChoice{3840, 2160, 30, nil}},
	}
	s = withPrefs(s, prefs)
	layout, err := buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout: %v", err)
	}
	if layout.Base != "eDP-1" {
		t.Fatalf("base = %q", layout.Base)
	}
	if len(layout.Outputs) != 2 {
		t.Fatalf("outputs = %#v", layout.Outputs)
	}
	base := layout.Outputs[0]
	if base.Name != "eDP-1" || base.X != 0 || base.Y != 2160 || !base.Primary {
		t.Fatalf("base placed = %#v", base)
	}
	tv := layout.Outputs[1]
	if tv.Name != "DP-2-3" || tv.X != 0 || tv.Y != 0 || tv.Mode.Width != 3840 || tv.Mode.Height != 2160 {
		t.Fatalf("TV placed = %#v", tv)
	}
	args := strings.Join(xrandrArgs(layout), " ")
	want := "xrandr --output eDP-1 --mode 1920x1080 --rate 60.01 --pos 0x2160 --primary " +
		"--output DP-2-3 --mode 3840x2160 --rate 30.00 --pos 0x0"
	if args != want {
		t.Fatalf("args:\n got %s\nwant %s", args, want)
	}
}

func TestBuildLayoutRightAndOff(t *testing.T) {
	s, _ := dockedState(t)
	prefs := map[string]Preference{
		"eDP-1":  {Position: PosOn, Mode: &ModeChoice{1920, 1080, 60.01, nil}},
		"DP-2-3": {Position: PosRight, Mode: &ModeChoice{1920, 1080, 60, nil}},
	}
	s = withPrefs(s, prefs)
	layout, err := buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout: %v", err)
	}
	if layout.Outputs[1].X != 1920 || layout.Outputs[1].Y != 0 {
		t.Fatalf("TV placed = %#v", layout.Outputs[1])
	}

	prefs["DP-2-3"] = Preference{Position: PosOff}
	s = withPrefs(s, prefs)
	layout, err = buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout off: %v", err)
	}
	if !layout.Outputs[1].Off {
		t.Fatalf("TV should be off: %#v", layout.Outputs[1])
	}
	if got := strings.Join(xrandrArgs(layout), " "); !strings.HasSuffix(got, "--output DP-2-3 --off") {
		t.Fatalf("off args = %s", got)
	}
}

func TestBuildLayoutMirror(t *testing.T) {
	s, _ := dockedState(t)
	prefs := map[string]Preference{
		"eDP-1":  {Position: PosOn},
		"DP-2-3": {Position: PosMirror},
	}
	s = withPrefs(s, prefs)
	layout, err := buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout: %v", err)
	}
	tv := layout.Outputs[1]
	if !tv.Mirror || tv.X != 0 || tv.Y != 0 {
		t.Fatalf("TV mirror = %#v", tv)
	}
	if tv.Mode.Width != 1920 || tv.Mode.Height != 1080 {
		t.Fatalf("mirror mode = %#v", tv.Mode)
	}
	args := strings.Join(xrandrArgs(layout), " ")
	if !strings.Contains(args, "--output DP-2-3 --mode 1920x1080 --rate 60.01 --same-as eDP-1") {
		t.Fatalf("mirror args = %s", args)
	}
	if strings.Contains(args, "--output DP-2-3 --mode 1920x1080 --rate 60.01 --pos") {
		t.Fatalf("mirror should not get --pos: %s", args)
	}
}

func TestBuildLayoutDesktopWithoutInternal(t *testing.T) {
	outputs, _, _, err := parseQuery(strings.ReplaceAll(dockedQuery, "eDP-1", "HDMI-0"))
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	p := &Provider{prefs: map[string]Preference{}}
	s := State{Outputs: connected(outputs)}
	p.decorate(&s)
	prefs := map[string]Preference{
		"HDMI-0": {Position: PosRight},
		"DP-2-3": {Position: PosRight},
	}
	s = withPrefs(s, prefs)
	layout, err := buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout: %v", err)
	}
	if layout.Base != "HDMI-0" {
		t.Fatalf("base = %q", layout.Base)
	}
	if layout.Outputs[1].X != 1920 {
		t.Fatalf("second output = %#v", layout.Outputs[1])
	}
}

func TestValidatePositionGuards(t *testing.T) {
	s, _ := dockedState(t)
	if err := validatePosition(s, "eDP-1", PosOff); err == nil {
		t.Fatal("turning off the internal panel should fail when no external is enabled")
	}
	if err := validatePosition(s, "eDP-1", PosOn); err != nil {
		t.Fatalf("turning on the internal panel: %v", err)
	}

	// Pretend the TV is on; the internal panel may then be turned off.
	for i := range s.Outputs {
		if s.Outputs[i].Name == "DP-2-3" {
			s.Outputs[i].Enabled = true
			s.Outputs[i].Width = 1920
			s.Outputs[i].Height = 1080
			s.Outputs[i].Position = PosRight
		}
	}
	if err := validatePosition(s, "eDP-1", PosOff); err != nil {
		t.Fatalf("turning off the internal panel with an external on: %v", err)
	}
	if err := validatePosition(s, "DP-2-3", PosMirror); err != nil {
		t.Fatalf("mirroring the internal panel: %v", err)
	}
	if err := validatePosition(s, "DP-2-3", PosOff); err != nil {
		t.Fatalf("turning off an external with the internal on: %v", err)
	}
	if err := validatePosition(s, "DP-2-3", "sideways"); err == nil {
		t.Fatal("invalid position should fail")
	}
}

func TestTurnOffRequiresUsableExternal(t *testing.T) {
	s, _ := dockedState(t)

	// The TV is connected but off.
	if msg := TurnOffBlocker(s, "eDP-1"); msg == "" {
		t.Fatal("a disabled external must not allow the laptop panel off")
	}

	// The TV is enabled but reports no modes, so it cannot take over.
	for i := range s.Outputs {
		if s.Outputs[i].Name == "DP-2-3" {
			s.Outputs[i].Enabled = true
			s.Outputs[i].Width = 1920
			s.Outputs[i].Height = 1080
			s.Outputs[i].Modes = nil
		}
	}
	if msg := TurnOffBlocker(s, "eDP-1"); msg == "" {
		t.Fatal("a mode-less external must not allow the laptop panel off")
	}
	if err := validatePosition(s, "eDP-1", PosOff); err == nil {
		t.Fatal("turning off the laptop panel with a mode-less external should fail")
	}

	// A current, usable mode lets the external become the base.
	for i := range s.Outputs {
		if s.Outputs[i].Name == "DP-2-3" {
			s.Outputs[i].Modes = []Mode{
				{Width: 1920, Height: 1080, Rate: 60, Current: true, Preferred: true},
			}
		}
	}
	if msg := TurnOffBlocker(s, "eDP-1"); msg != "" {
		t.Fatalf("usable external should allow laptop off: %s", msg)
	}
	if err := validatePosition(s, "eDP-1", PosOff); err != nil {
		t.Fatalf("turning off the laptop panel with a usable external: %v", err)
	}
}

func TestBuildLayoutFallsBackToInternal(t *testing.T) {
	outputs, _, _, err := parseQuery(dockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	p := &Provider{prefs: map[string]Preference{}}
	s := State{Outputs: connected(outputs)}
	p.decorate(&s)
	for i := range s.Outputs {
		if s.Outputs[i].Name == "DP-2-3" {
			s.Outputs[i].Enabled = true
			s.Outputs[i].Width = 1920
			s.Outputs[i].Height = 1080
			s.Outputs[i].Modes = nil
		}
	}
	prefs := map[string]Preference{
		"eDP-1":  {Position: PosOff},
		"DP-2-3": {Position: PosRight},
	}
	s = withPrefs(s, prefs)
	layout, err := buildLayout(s, prefs)
	if err != nil {
		t.Fatalf("buildLayout: %v", err)
	}
	if layout.Base != "eDP-1" {
		t.Fatalf("base = %q, want the internal panel", layout.Base)
	}
	for _, out := range layout.Outputs {
		if out.Name == "DP-2-3" && !out.Off {
			t.Fatalf("mode-less external should be off: %#v", out)
		}
	}
}

func TestEnsureInternalOn(t *testing.T) {
	p := &Provider{prefs: map[string]Preference{
		"eDP-1": {Position: PosOff},
	}}
	s := State{Internal: "eDP-1"}
	if !p.ensureInternalOn(&s) {
		t.Fatal("startup should turn a remembered laptop-off back on")
	}
	if got := p.prefs["eDP-1"].Position; got != PosOn {
		t.Fatalf("internal position = %q, want %q", got, PosOn)
	}
	if p.ensureInternalOn(&s) {
		t.Fatal("a second startup pass should be a no-op")
	}
}

func TestRestoreInternalWithoutTakeover(t *testing.T) {
	s, _ := dockedState(t)
	p := &Provider{prefs: map[string]Preference{
		"eDP-1": {Position: PosOff},
	}}
	if !p.restoreInternalIfNoTakeover(&s) {
		t.Fatal("laptop should come back when no external can take over")
	}
	if got := p.prefs["eDP-1"].Position; got != PosOn {
		t.Fatalf("internal position = %q, want %q", got, PosOn)
	}

	p.prefs["eDP-1"] = Preference{Position: PosOff}
	for i := range s.Outputs {
		if s.Outputs[i].Name == "DP-2-3" {
			s.Outputs[i].Enabled = true
			s.Outputs[i].Width = 1920
			s.Outputs[i].Height = 1080
			s.Outputs[i].Modes = []Mode{
				{Width: 1920, Height: 1080, Rate: 60, Current: true, Preferred: true},
			}
		}
	}
	if p.restoreInternalIfNoTakeover(&s) {
		t.Fatal("laptop should stay off while a usable external is active")
	}
	if got := p.prefs["eDP-1"].Position; got != PosOff {
		t.Fatalf("internal position = %q, want %q", got, PosOff)
	}
}

func TestUndockedOnlyOneDisplay(t *testing.T) {
	outputs, _, _, err := parseQuery(undockedQuery)
	if err != nil {
		t.Fatalf("parseQuery: %v", err)
	}
	p := &Provider{prefs: map[string]Preference{}}
	s := State{Outputs: connected(outputs)}
	p.decorate(&s)
	if s.Base != "eDP-1" || s.Internal != "eDP-1" {
		t.Fatalf("base/internal = %q/%q", s.Base, s.Internal)
	}
	if len(s.Outputs) != 1 {
		t.Fatalf("outputs = %#v", s.Outputs)
	}
	if err := validatePosition(s, "eDP-1", PosOff); err == nil {
		t.Fatal("the last display must not be turned off")
	}
}

func TestRateLabel(t *testing.T) {
	cases := map[float64]string{
		60:    "60",
		60.01: "60.01",
		59.94: "59.94",
		30:    "30",
		29.97: "29.97",
	}
	for in, want := range cases {
		if got := RateLabel(in); got != want {
			t.Fatalf("RateLabel(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestApplyIgnoresNoneAndRejectsUnknown(t *testing.T) {
	p := &Provider{prefs: map[string]Preference{}}
	if err := p.Apply("act:none"); err != nil {
		t.Fatalf("act:none: %v", err)
	}
	if err := p.Apply("act:bogus"); err == nil {
		t.Fatal("unknown action should fail")
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
