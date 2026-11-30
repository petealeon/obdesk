package ui

import (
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
		"> Master: 100%\tact:target:master",
		"Applications\tact:none",
		"Output Device\tact:none",
		"Input\tact:none",
		"Details >\tact:none",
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
		"  Firefox  50%  (playing)\tact:target:app:Firefox",
		"  Stale  25%  (idle)\tact:none",
		"> 2 - ThinkPad Dock U <\tact:device:2",
		"  [0] 0 - Realtek ALC257\tact:device:0",
		"  n - next output device\tact:device:next",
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
		"> Master: 100%\tact:target:master",
		"  -\tact:vol:-0.05",
		"  +\tact:vol:+0.05",
		"  25%\tact:volset:0.25",
		"  50%\tact:volset:0.50",
		"  75%\tact:volset:0.75",
		"  100%\tact:volset:1.00",
		"  Mute\tact:mute",
		"",
		"Applications\tact:none",
		"  none seen yet\tact:none",
		"",
		"Output Device\tact:none",
		"> 0 - Internal <\tact:device:0",
		"  n - next output device\tact:device:next",
		"",
		"Input\tact:none",
		"  level not exposed by sndiod\tact:none",
		"  mute not exposed by sndiod\tact:none",
		"  Recording off (kern.audio.record=0)\tact:none",
		"",
		"Details >\tact:none",
		"\tno controls\tact:none",
		"",
	}, "\n")
	if got := Menu(s); got != want {
		t.Fatalf("Menu() =\n%s\nwant:\n%s", got, want)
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
	if !strings.Contains(got, "> 0 - Internal <\tact:device:0") {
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
	if !strings.Contains(got, "  Master: 100%\tact:target:master") {
		t.Fatalf("menu does not expose the master target:\n%s", got)
	}
	if !strings.Contains(got, "> Firefox  50%  (playing)\tact:target:app:Firefox") {
		t.Fatalf("menu does not mark the selected app target:\n%s", got)
	}
}
