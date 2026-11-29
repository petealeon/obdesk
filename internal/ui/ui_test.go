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
	if !strings.Contains(got, "AUDIO  1[0] Dock  *current\tact:device:0") {
		t.Fatalf("menu does not expose device 0 as a top-level switch:\n%s", got)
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
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5}},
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
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5}},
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

func TestMenuSuggestsOneTimeSetupWithOneDevice(t *testing.T) {
	s := audio.State{
		Controls:     map[string]string{"output.level": "1.000"},
		Devices:      []audio.Device{{Name: "0", Display: "Internal", Selected: true, Physical: true}},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}

	got := Menu(s)
	if !strings.Contains(got, "run tools/setup-sndiod.sh once") {
		t.Fatalf("menu does not suggest one-time setup:\n%s", got)
	}
}

func TestMenuExposesAllPhysicalDevices(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{"output.level": "1.000"},
		Devices: []audio.Device{
			{Name: "0", Display: "Realtek ALC257", Physical: true},
			{Name: "1", Display: "Native Instruments Komplete Audio 1", Physical: true},
			{Name: "2", Display: "ThinkPad Dock U", Selected: true, Physical: true},
		},
		OutputLevel:  1,
		VolumeTarget: audio.MasterTarget,
	}

	got := Menu(s)
	for _, want := range []string{
		"AUDIO  1[0] Realtek ALC257\tact:device:0",
		"2[1] Native Instruments Komplete Audio 1\tact:device:1",
		"3[2] ThinkPad Dock U  *current\tact:device:2",
		"n      next output device\tact:device:next",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("menu missing %q:\n%s", want, got)
		}
	}
}

func TestMenuMarksVolumeTarget(t *testing.T) {
	s := audio.State{
		Controls: map[string]string{
			"output.level":      "1.000",
			"app/Firefox.level": "0.500",
		},
		Devices:      []audio.Device{{Name: "0", Display: "Internal", Selected: true}},
		Apps:         []audio.App{{Name: "Firefox", Level: 0.5}},
		OutputLevel:  1,
		VolumeTarget: "Firefox",
	}

	got := Menu(s)
	if !strings.Contains(got, "  Master  100%\tact:target:master") {
		t.Fatalf("menu does not expose the master target:\n%s", got)
	}
	if !strings.Contains(got, "> Firefox  50%\tact:target:app:Firefox") {
		t.Fatalf("menu does not mark the selected app target:\n%s", got)
	}
}
