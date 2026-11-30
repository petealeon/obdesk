package main

import (
	"bytes"
	"testing"

	"obdesk/internal/audio"
)

func TestShouldFlashHUD(t *testing.T) {
	cases := []struct {
		name   string
		cmd    string
		args   []string
		action string
		want   bool
	}{
		{"volume up", "volume", []string{"up"}, "", true},
		{"device switch", "device", []string{"next"}, "", true},
		{"master level set", "set", []string{"output.level", "0.5"}, "", true},
		{"input set", "set", []string{"input.level", "0.5"}, "", false},
		{"menu volume action", "menu", nil, "act:volset:0.50", true},
		{"menu mute action", "menu", nil, "act:mute", true},
		{"menu app action", "menu", nil, "act:app:Firefox:-0.05", true},
		{"menu target selection", "menu", nil, "act:target:app:Firefox", false},
		{"state query", "state", nil, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldFlashHUD(tc.cmd, tc.args, tc.action); got != tc.want {
				t.Fatalf("shouldFlashHUD(%q, %v, %q) = %v, want %v",
					tc.cmd, tc.args, tc.action, got, tc.want)
			}
		})
	}
}

type bufferCloser struct {
	bytes.Buffer
}

func (*bufferCloser) Close() error { return nil }

func TestHUDUpdateSkipsTransient(t *testing.T) {
	state := audio.State{
		Devices:      []audio.Device{{Name: "2", Display: "Dock", Selected: true}},
		OutputLevel:  0.5,
		VolumeTarget: audio.MasterTarget,
	}

	for _, transient := range []bool{false, true} {
		in := &bufferCloser{}
		h := &HUD{enabled: true, transient: transient, stdin: in}
		h.Update(state)

		got := in.String()
		if transient && got != "" {
			t.Fatalf("transient HUD update wrote %q, want no frame", got)
		}
		if !transient && got == "" {
			t.Fatal("persistent HUD update wrote no frame")
		}
	}
}
