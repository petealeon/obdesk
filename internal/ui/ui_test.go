package ui

import (
	"regexp"
	"strings"
	"testing"

	"obdesk/internal/audio"
)

func TestMenuOmitsUnavailableInputActions(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{
			"output.level": "1.000",
			"output.mute":  "0",
		},
		Devices: []audio.Device{
			{Name: "0", Display: "Dock", Selected: true},
		},
		Raw: []string{
			"output.level=1.000",
			"output.mute=0",
			"server.device=0(Dock)",
		},
		VolumeTarget: audio.MasterTarget,
		OutputLevel:  1,
	}

	got := Menu(s)
	if strings.Contains(got, "act:input") {
		t.Fatalf("menu contains input actions without input controls:\n%s", got)
	}
	if !strings.Contains(got, "level not exposed by sndiod") {
		t.Fatalf("menu does not explain missing input level:\n%s", got)
	}
	if !strings.Contains(got, "mute not exposed by sndiod") {
		t.Fatalf("menu does not explain missing input mute:\n%s", got)
	}
	if !strings.Contains(got, "act:volset:0.50") {
		t.Fatalf("menu lost master volume actions:\n%s", got)
	}
}

func TestMenuFollowsRequestedLayout(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{"output.level": "1.000"},
		Devices: []audio.Device{
			{Name: "0", Display: "Realtek ALC257", Physical: true},
			{Name: "2", Display: "ThinkPad Dock U", Selected: true, Physical: true},
		},
		Apps: []audio.App{
			{Name: "Firefox", Level: 0.5, Active: true},
			{Name: "Stale", Level: 0.25},
		},
		Raw:          []string{"output.level=1.000"},
		VolumeTarget: audio.MasterTarget,
		OutputLevel:  1,
	}

	got := Menu(s)
	sections := []string{
		"AUDIO\tact:none",
		"> [m] Master: 100%\tact:target:master",
		"Applications\tact:none",
		"Output Device\tact:none",
		"Input\tact:none",
		"[dd] Details >\tact:none",
	}
	last := -1
	for _, section := range sections {
		i := strings.Index(got, section)
		if i < 0 {
			t.Fatalf("menu missing section %q:\n%s", section, got)
		}
		if i <= last {
			t.Fatalf("section %q is out of order:\n%s", section, got)
		}
		last = i
	}

	for _, want := range []string{
		"  [aa] Firefox  50%  (playing)\tact:target:app:Firefox",
		"  [ab] Stale  25%  (idle)\tact:none",
		"> [o2] 2 - ThinkPad Dock U <\tact:device:2",
		"  [o0] 0 - Realtek ALC257\tact:device:0",
		"  [on] next output device\tact:device:next",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("menu missing %q:\n%s", want, got)
		}
	}
}

func TestMenuMatchesEarlierSpecExactly(t *testing.T) {
	s := audio.State{
		Controls:     map[string]string{"output.level": "1.000"},
		Devices:      []audio.Device{{Name: "0", Display: "Internal", Selected: true, Physical: true}},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}

	want := strings.Join([]string{
		"AUDIO\tact:none",
		"> [m] Master: 100%\tact:target:master",
		"  [m-] -\tact:vol:-0.05",
		"  [m+] +\tact:vol:+0.05",
		"  [m25] 25%\tact:volset:0.25",
		"  [m50] 50%\tact:volset:0.50",
		"  [m75] 75%\tact:volset:0.75",
		"  [m100] 100%\tact:volset:1.00",
		"  [mm] Mute\tact:mute",
		"",
		"Applications\tact:none",
		"  none seen yet\tact:none",
		"",
		"Output Device\tact:none",
		"> [o0] 0 - Internal <\tact:device:0",
		"  [on] next output device\tact:device:next",
		"",
		"Input\tact:none",
		"  level not exposed by sndiod\tact:none",
		"  mute not exposed by sndiod\tact:none",
		"  Recording off (kern.audio.record=0)\tact:none",
		"",
		"[dd] Details >\tact:none",
		"\tno controls\tact:none",
		"",
	}, "\n")
	if got := Menu(s); got != want {
		t.Fatalf("Menu() =\n%s\nwant:\n%s", got, want)
	}
}

func TestMenuShortcutsAreUnique(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{
			"output.level": "1.000",
			"input.level":  "0.500",
			"input.mute":   "0",
		},
		Devices: []audio.Device{
			{Name: "0", Display: "Internal", Selected: true},
			{Name: "1", Display: "Interface"},
			{Name: "2", Display: "Dock"},
			{Name: "3", Display: "Spare"},
		},
		Apps: []audio.App{
			{Name: "Firefox", Level: 0.5, Active: true},
			{Name: "Mpv", Level: 0.25},
		},
		Raw:          []string{"output.level=1.000"},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}

	code := regexp.MustCompile(`^[\t> ]*\[([a-z0-9+-]+)\]`)
	seen := map[string]bool{}
	for _, row := range strings.Split(Menu(s), "\n") {
		m := code.FindStringSubmatch(row)
		if m == nil {
			continue
		}
		if seen[m[1]] {
			t.Fatalf("duplicate shortcut %q in row %q", m[1], row)
		}
		seen[m[1]] = true
	}
	for _, want := range []string{"m", "m-", "m+", "m25", "m50", "m75", "m100", "mm", "aa", "ab", "o0", "o1", "o2", "o3", "on", "il", "i-", "i+", "im", "dd"} {
		if !seen[want] {
			t.Fatalf("shortcut %q missing from menu", want)
		}
	}
	if strings.Contains(Menu(s), "\t[aa-]") {
		t.Fatal("app adjustment became a submenu instead of a direct action")
	}
}

func TestMenuKeepsLayoutWithOneDevice(t *testing.T) {
	s := audio.State{
		Controls:     map[string]string{"output.level": "1.000"},
		Devices:      []audio.Device{{Name: "0", Display: "Internal", Selected: true, Physical: true}},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}

	got := Menu(s)
	if strings.Contains(got, "setup-sndiod") {
		t.Fatalf("menu gained a setup hint outside the requested layout:\n%s", got)
	}
	if !strings.Contains(got, "> [o0] 0 - Internal <\tact:device:0") {
		t.Fatalf("menu lost the single selected device:\n%s", got)
	}
}

func TestHUDIsOneLineWithSelectedApp(t *testing.T) {
	s := audio.State{
		Devices: []audio.Device{
			{Name: "0", Display: "Internal"},
			{Name: "2", Display: "ThinkPad Dock U", Selected: true, Physical: true},
		},
		OutputLevel:  1,
		InputLevel:   0.9,
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5, Active: true}},
		VolumeTarget: "Firefox",
	}

	got := HUD(s)
	want := "Audio ThinkPad Dock U 100% < Firefox 50%\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
	if strings.Contains(got, "INPUT") {
		t.Fatalf("HUD still shows input level:\n%s", got)
	}
}

func TestHUDDoesNotMarkUnselectedApp(t *testing.T) {
	s := audio.State{
		Devices:      []audio.Device{{Name: "2", Display: "ThinkPad Dock U", Selected: true}},
		OutputLevel:  0.5,
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5, Active: true}},
		VolumeTarget: audio.MasterTarget,
	}

	got := HUD(s)
	if !strings.Contains(got, "Audio ThinkPad Dock U 50% Firefox 50%") {
		t.Fatalf("HUD lost the inline app line:\n%s", got)
	}
	if strings.Contains(got, "<") {
		t.Fatalf("HUD marked an app as the volume target:\n%s", got)
	}
}

func TestHUDIgnoresInactiveApps(t *testing.T) {
	s := audio.State{
		Devices:     []audio.Device{{Name: "2", Display: "ThinkPad Dock U", Selected: true}},
		OutputLevel: 0.5,
		Apps: []audio.App{
			{Name: "StaleFirefox", Level: 0.5},
		},
		VolumeTarget: audio.MasterTarget,
	}

	got := HUD(s)
	want := "Audio ThinkPad Dock U 50%\n\n"
	if got != want {
		t.Fatalf("HUD = %q, want %q", got, want)
	}
}

func TestMenuMarksVolumeTarget(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{
			"output.level":      "1.000",
			"app/Firefox.level": "0.500",
		},
		Devices:      []audio.Device{{Name: "0", Display: "Internal", Selected: true}},
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5, Active: true}},
		OutputLevel:  1,
		VolumeTarget: "Firefox",
	}

	got := Menu(s)
	if !strings.Contains(got, "  [m] Master: 100%\tact:target:master") {
		t.Fatalf("menu does not expose the master target:\n%s", got)
	}
	if !strings.Contains(got, "> [aa] Firefox  50%  (playing)\tact:target:app:Firefox") {
		t.Fatalf("menu does not mark the selected app target:\n%s", got)
	}
}
