package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"obdesk/internal/audio"
	"obdesk/internal/launch"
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
		{"master mute set", "set", []string{"output.mute", "!"}, "", true},
		{"app level set", "set", []string{"app/firefox.level", "+0.05"}, "", true},
		{"input set", "set", []string{"input.level", "0.5"}, "", false},
		{"menu volume up", "menu", nil, "act:vol:+0.05", true},
		{"menu volume down", "menu", nil, "act:vol:-0.05", true},
		{"menu master up", "menu", nil, "act:master:+0.05", true},
		{"menu master down", "menu", nil, "act:master:-0.05", true},
		{"menu mute", "menu", nil, "act:mute", true},
		{"menu target master", "menu", nil, "act:target:master", true},
		{"menu target app", "menu", nil, "act:target:app:firefox", true},
		{"menu device", "menu", nil, "act:device:2", true},
		{"menu no action", "menu", nil, "act:none", false},
		{"display menu position", "menu", []string{"display"}, "act:pos:HDMI-1:above", false},
		{"display menu mode", "menu", []string{"display"}, "act:mode:HDMI-1:1920:1080:60.00", false},
		{"display position", "display-position", []string{"HDMI-1", "above"}, "", false},
		{"display restore", "display-restore", nil, "", false},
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

func testState() audio.State {
	return audio.State{
		Devices:      []audio.Device{{Name: "2", Display: "Dock", Selected: true}},
		OutputLevel:  0.5,
		VolumeTarget: audio.MasterTarget,
	}
}

func TestHUDUpdateModes(t *testing.T) {
	for _, tc := range []struct {
		mode      hudMode
		wantWrite bool
	}{
		{hudPersistent, true},
		{hudNotice, true},
		{hudTransient, false},
		{hudOff, false},
	} {
		in := &bufferCloser{}
		h := NewHUD(testState)
		h.mode = tc.mode
		h.stdin = in
		h.Update()

		got := in.String()
		if tc.wantWrite && got == "" {
			t.Fatalf("mode %v wrote no frame", tc.mode)
		}
		if !tc.wantWrite && got != "" {
			t.Fatalf("mode %v wrote %q, want no frame", tc.mode, got)
		}
	}
}

func TestHUDSuppressesNoticeLineWhenToggledOff(t *testing.T) {
	notices := []launch.Notice{{
		Label:   "Firefox",
		PID:     1,
		ReadyAt: time.Now().Add(-time.Second),
	}}
	h := NewHUD(testState)
	h.notices = func() []launch.Notice { return notices }
	h.mode = hudPersistent
	h.stdin = &bufferCloser{}

	if err := h.Toggle(); err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	if h.mode != hudOff {
		t.Fatalf("mode = %v, want hudOff", h.mode)
	}
	if !h.suppressed {
		t.Fatal("toggling off during a notice did not suppress it")
	}

	// A ready notice must not restart the HUD while suppressed.
	h.RefreshNotices()
	if h.mode != hudOff {
		t.Fatalf("suppressed notice restarted the HUD in mode %v", h.mode)
	}

	h.mu.Lock()
	notices = nil
	h.mu.Unlock()
	h.RefreshNotices()
	if h.suppressed {
		t.Fatal("suppression was not released when the notice cleared")
	}
}

func TestHUDToggleNoticeTurnsItOff(t *testing.T) {
	notices := []launch.Notice{{
		Label:   "Firefox",
		PID:     1,
		ReadyAt: time.Now().Add(-time.Second),
	}}
	h := NewHUD(testState)
	h.notices = func() []launch.Notice { return notices }
	h.mode = hudNotice
	h.stdin = &bufferCloser{}

	if err := h.Toggle(); err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	if h.mode != hudOff {
		t.Fatalf("mode = %v, want hudOff", h.mode)
	}
	if !h.suppressed {
		t.Fatal("toggling off a notice HUD did not suppress the notice")
	}
}

func TestHUDNoticeStartsAndStops(t *testing.T) {
	script := filepath.Join(t.TempDir(), "obhud")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nwhile IFS= read -r line; do :; done\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBDESK_HUD", script)

	notices := []launch.Notice{{
		Label:   "Firefox",
		PID:     1,
		ReadyAt: time.Now().Add(-time.Second),
	}}
	h := NewHUD(testState)
	h.notices = func() []launch.Notice { return notices }

	h.RefreshNotices()
	if h.mode != hudNotice {
		t.Fatalf("mode = %v, want hudNotice", h.mode)
	}
	if h.stdin == nil || h.cmd == nil {
		t.Fatal("notice HUD did not start")
	}

	h.mu.Lock()
	notices = nil
	h.mu.Unlock()
	h.RefreshNotices()
	if h.mode != hudOff {
		t.Fatalf("mode = %v, want hudOff after the notice cleared", h.mode)
	}
	if h.stdin != nil || h.cmd != nil {
		t.Fatal("notice HUD did not stop")
	}
}

func TestHUDFlashWritesNoticeDuringActiveLaunch(t *testing.T) {
	notices := []launch.Notice{{
		Label:   "Firefox",
		PID:     1,
		ReadyAt: time.Now().Add(-time.Second),
	}}
	in := &bufferCloser{}
	h := NewHUD(testState)
	h.notices = func() []launch.Notice { return notices }
	h.mode = hudNotice
	h.stdin = in

	h.Flash()
	got := in.String()
	if !strings.Contains(got, "Opening Firefox") {
		t.Fatalf("flash during a launch lost the notice: %q", got)
	}
	if !h.hideAt.After(time.Now()) {
		t.Fatal("flash during a notice did not schedule a hide time")
	}
}
