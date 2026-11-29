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
