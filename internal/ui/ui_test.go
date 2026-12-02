package ui

import (
	"strings"
	"testing"

	"obdesk/internal/audio"
	"obdesk/internal/display"
)

func lineWith(menu, substr string) string {
	for _, line := range strings.Split(menu, "\n") {
		if strings.Contains(line, substr) {
			return line
		}
	}
	return ""
}

func baseState() audio.State {
	return audio.State{
		Controls: map[string]string{"output.level": "1.000"},
		Devices: []audio.Device{
			{Name: "0", Display: "Internal"},
			{Name: "2", Display: "ThinkPad Dock U", Selected: true},
		},
		Apps: []audio.App{
			{Name: "firefox", Level: 0.5},
			{Name: "mpv", Level: 0.9},
		},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}
}

func TestMenuLayoutOrderAndTrim(t *testing.T) {
	got := Menu(baseState())

	order := []string{"[ Output Device ]\tact:none", "[ Master ]\tact:none", "[ Applications ]\tact:none"}
	last := -1
	for _, section := range order {
		i := strings.Index(got, section)
		if i < 0 {
			t.Fatalf("menu missing section %q:\n%s", section, got)
		}
		if i <= last {
			t.Fatalf("section %q is out of order:\n%s", section, got)
		}
		last = i
	}

	for _, unwanted := range []string{
		"Input\tact:none",
		"Details",
		"act:input",
		"act:volset",
		"act:app:",
		"idle",
		"none seen yet",
	} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("menu still contains %q:\n%s", unwanted, got)
		}
	}
}

func TestMenuNumbersDevicesFromOne(t *testing.T) {
	got := Menu(baseState())

	internal := lineWith(got, "Internal")
	if !strings.HasPrefix(internal, "1.    ") {
		t.Fatalf("first device is not numbered 1: %q", internal)
	}
	if !strings.HasSuffix(internal, "\tact:device:0") {
		t.Fatalf("first device action = %q", internal)
	}

	dock := lineWith(got, "ThinkPad Dock U")
	if !strings.HasPrefix(dock, "2. >> ") || !strings.HasSuffix(dock, " <<\tact:device:2") {
		t.Fatalf("selected device is not marked and numbered 2: %q", dock)
	}
}

func TestMenuMarksVolumeTarget(t *testing.T) {
	s := baseState()
	got := Menu(s)
	if !strings.HasPrefix(lineWith(got, "Master  100%"), ">> ") {
		t.Fatalf("master is not marked as the target:\n%s", got)
	}
	if strings.HasPrefix(lineWith(got, "Firefox"), ">> ") {
		t.Fatalf("app is marked while master is the target:\n%s", got)
	}

	s.VolumeTarget = "firefox"
	got = Menu(s)
	if strings.HasPrefix(lineWith(got, "Master  100%"), ">> ") {
		t.Fatalf("master is still marked while an app is the target:\n%s", got)
	}
	if !strings.HasPrefix(lineWith(got, "Firefox"), ">> ") {
		t.Fatalf("selected app is not marked:\n%s", got)
	}
	if !strings.HasSuffix(lineWith(got, "Firefox"), "\tact:target:app:firefox") {
		t.Fatalf("selected app action is wrong:\n%s", got)
	}
}

func TestMenuMasterRowsAdjustOutputDirectly(t *testing.T) {
	s := baseState()
	s.VolumeTarget = "firefox"
	got := Menu(s)
	if line := lineWith(got, "     -"); !strings.HasSuffix(line, "\tact:master:-0.05") {
		t.Fatalf("master down action = %q", line)
	}
	if line := lineWith(got, "     +"); !strings.HasSuffix(line, "\tact:master:+0.05") {
		t.Fatalf("master up action = %q", line)
	}
}

func TestMenuShowsOnlyLiveApps(t *testing.T) {
	s := baseState()
	s.Apps = []audio.App{{Name: "firefox", Level: 0.5}}
	got := Menu(s)
	if strings.Contains(got, "mpv") {
		t.Fatalf("menu shows an app that is not in the live state:\n%s", got)
	}
	if !strings.Contains(got, "Firefox") {
		t.Fatalf("menu lost the live app:\n%s", got)
	}
}

func TestMenuEmptyStates(t *testing.T) {
	s := audio.State{
		Controls:     map[string]string{"output.level": "0.500"},
		OutputLevel:  0.5,
		VolumeTarget: audio.MasterTarget,
	}
	got := Menu(s)
	if !strings.Contains(got, "none connected") {
		t.Fatalf("menu does not explain an empty device list:\n%s", got)
	}
	if !strings.Contains(got, "none playing") {
		t.Fatalf("menu does not explain an empty app list:\n%s", got)
	}
}

func TestHUDTargetApp(t *testing.T) {
	s := baseState()
	s.VolumeTarget = "firefox"
	got := HUD(s, "")
	want := "Audio ThinkPad Dock U 100% < Firefox 50%\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
}

func TestHUDMasterShowsAllLiveApps(t *testing.T) {
	s := baseState()
	got := HUD(s, "")
	want := "Audio ThinkPad Dock U 100% Firefox 50%, mpv 90%\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
}

func TestHUDNoticeSecondLine(t *testing.T) {
	s := baseState()
	got := HUD(s, "Opening Firefox")
	want := "Audio ThinkPad Dock U 100% Firefox 50%, mpv 90%\nOpening Firefox\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
}

func TestHUDNoAppsAndMute(t *testing.T) {
	s := audio.State{
		Devices:     []audio.Device{{Name: "0", Display: "Internal", Selected: true}},
		OutputLevel: 0.5,
		OutputMute:  true,
	}
	got := HUD(s, "")
	want := "Audio Internal MUTED\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
}

func TestHUDUnknownDevice(t *testing.T) {
	s := audio.State{OutputLevel: 0.5}
	got := HUD(s, "")
	if !strings.HasPrefix(got, "Audio unknown 50%") {
		t.Fatalf("HUD does not handle a missing device: %q", got)
	}
}

func displayState() display.State {
	return display.State{
		Internal: "eDP-1",
		Base:     "eDP-1",
		Outputs: []display.Output{
			{
				Name: "eDP-1", Connected: true, Enabled: true, Primary: true,
				Width: 1920, Height: 1080, Position: display.PosOn,
				Modes: []display.Mode{
					{Width: 1920, Height: 1080, Rate: 60.01, Preferred: true, Current: true},
					{Width: 1280, Height: 720, Rate: 60.01},
				},
			},
			{
				Name: "DP-2-3", Connected: true, Position: display.PosAbove,
				Modes: []display.Mode{
					{Width: 1920, Height: 1080, Rate: 60, Preferred: true},
					{Width: 3840, Height: 2160, Rate: 30},
					{Width: 1280, Height: 720, Rate: 60},
				},
			},
		},
	}
}

func TestDisplayMenuPositionsAndResolutions(t *testing.T) {
	got := DisplayMenu(displayState())

	for _, want := range []string{
		"[ Display ]",
		"1. >> eDP-1 (laptop)",
		"2.    DP-2-3 (external)",
		"[ eDP-1 (laptop) ]",
		"[ DP-2-3 (external) ]",
		"[ Resolution ]",
		">> Above eDP-1",
		"Mirror eDP-1",
		"3840x2160 30Hz (4K)",
		"act:mode:DP-2-3:3840x2160:30.00",
		"1920x1080 60Hz (native, 1080p)",
		"act:pos:DP-2-3:above",
	} {
		if lineWith(got, want) == "" {
			t.Fatalf("display menu missing %q:\n%s", want, got)
		}
	}
}

func TestDisplayMenuProtectsLastOutput(t *testing.T) {
	s := displayState()
	s.Outputs = s.Outputs[:1]
	got := DisplayMenu(s)
	if lineWith(got, "Off (no external display is on and usable)") == "" {
		t.Fatalf("last output should not be switchable off:\n%s", got)
	}
	if lineWith(got, "act:pos:eDP-1:off") != "" {
		t.Fatalf("last output still offers an off action:\n%s", got)
	}
}

func TestDisplayMenuBlocksUnusableExternal(t *testing.T) {
	s := displayState()
	s.Outputs[1].Enabled = true
	s.Outputs[1].Width = 1920
	s.Outputs[1].Height = 1080
	s.Outputs[1].Position = display.PosRight
	s.Outputs[1].Modes = nil

	got := DisplayMenu(s)
	if lineWith(got, "Off (no external display is on and usable)") == "" {
		t.Fatalf("laptop off should be blocked for a mode-less external:\n%s", got)
	}
	if lineWith(got, "act:pos:eDP-1:off") != "" {
		t.Fatalf("mode-less external still allows laptop off:\n%s", got)
	}

	s.Outputs[1].Modes = []display.Mode{
		{Width: 1920, Height: 1080, Rate: 60, Current: true},
	}
	got = DisplayMenu(s)
	if lineWith(got, "act:pos:eDP-1:off") == "" {
		t.Fatalf("usable external should allow laptop off:\n%s", got)
	}
}
