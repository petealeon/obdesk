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
	if !strings.Contains(got, "\t> Device 0 - Dock\tact:device:0") {
		t.Fatalf("menu does not expose devices as a submenu:\n%s", got)
	}
}

func TestHUDIsCompact(t *testing.T) {
	s := audio.State{
		Devices: []audio.Device{
			{Name: "0", Display: "Internal"},
			{Name: "2", Display: "ThinkPad Dock U", Selected: true, Physical: true},
		},
		OutputLevel: 0.5,
		InputLevel:  0.9,
	}

	got := HUD(s)
	if strings.Contains(got, "INPUT") {
		t.Fatalf("HUD still shows input level:\n%s", got)
	}
	if !strings.Contains(got, "AUDIO  ThinkPad Dock U  50%") {
		t.Fatalf("HUD lost the audio line:\n%s", got)
	}
	if strings.Contains(got, "REC OFF") {
		t.Fatalf("HUD still shows idle recording state:\n%s", got)
	}
	if count := strings.Count(strings.TrimSpace(got), "\n"); count != 0 {
		t.Fatalf("HUD should be one line when idle, got %d newlines:\n%s", count, got)
	}
}

func TestMenuSuggestsOneTimeSetupWithOneDevice(t *testing.T) {
	s := audio.State{
		Controls:    map[string]string{"output.level": "1.000"},
		Devices:     []audio.Device{{Name: "0", Display: "Internal", Selected: true, Physical: true}},
		OutputLevel: 1,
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
		OutputLevel: 1,
	}

	got := Menu(s)
	for _, want := range []string{
		"act:device:0",
		"act:device:1",
		"\t> Device 2 - ThinkPad Dock U\tact:device:2",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("menu missing %q:\n%s", want, got)
		}
	}
}
