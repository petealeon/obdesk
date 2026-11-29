package audio

import (
	"reflect"
	"testing"
)

const testDmesg = `azalia0 at pci0 dev 31 function 3 "Intel 200 Series HD Audio" rev 0x21: msi
azalia0: codecs: Realtek ALC257, Intel/0x280b, using Realtek ALC257
audio0 at azalia0
uaudio0 at uhub3 port 3 configuration 1 interface 1 "Native Instruments Komplete Audio 1" rev 2.00/0.13 addr 5
audio1 at uaudio0
uaudio1 at uhub3 port 4 configuration 1 interface 1 "Generic ThinkPad Dock USB Audio" rev 2.00/0.12 addr 6
audio2 at uaudio1
`

func TestPhysicalDevices(t *testing.T) {
	paths := []string{
		"/dev/audio0",
		"/dev/audio1",
		"/dev/audio2",
		"/dev/audio3", // stale node with no dmesg entry
	}

	got := physicalDevices("2", testDmesg, paths)
	want := []Device{
		{Name: "0", Display: "Internal", Physical: true},
		{Name: "1", Display: "USB audio interface", Physical: true},
		{Name: "2", Display: "Dock", Selected: true, Physical: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("physicalDevices() = %#v, want %#v", got, want)
	}
}

func TestSndiodDevice(t *testing.T) {
	for _, tc := range []struct {
		flags string
		want  string
	}{
		{"-f rsnd/2", "2"},
		{"-f rsnd/0,mixer", "0"},
		{"", ""},
	} {
		if got := sndiodDevice(tc.flags); got != tc.want {
			t.Errorf("sndiodDevice(%q) = %q, want %q", tc.flags, got, tc.want)
		}
	}
}

func TestSwitchSteps(t *testing.T) {
	t.Setenv("OBDESK_SWITCH_AUDIO", "")
	steps, err := switchSteps("1")
	if err != nil {
		t.Fatalf("switchSteps: %v", err)
	}
	want := [][]string{
		{"doas", "-n", "/usr/sbin/rcctl", "set", "sndiod", "flags", "-f rsnd/1"},
		{"doas", "-n", "/usr/sbin/rcctl", "restart", "sndiod"},
	}
	if !reflect.DeepEqual(steps, want) {
		t.Fatalf("switchSteps() = %#v, want %#v", steps, want)
	}

	t.Setenv("OBDESK_SWITCH_AUDIO", "/home/peter/bin/switch-audio")
	steps, err = switchSteps("2")
	if err != nil {
		t.Fatalf("switchSteps with helper: %v", err)
	}
	want = [][]string{{"/home/peter/bin/switch-audio", "2"}}
	if !reflect.DeepEqual(steps, want) {
		t.Fatalf("switchSteps(helper) = %#v, want %#v", steps, want)
	}
}

func TestSwitchStepsRejectsBadDevice(t *testing.T) {
	if _, err := switchSteps("0; rm -rf /"); err == nil {
		t.Fatal("switchSteps accepted a non-numeric device")
	}
}
