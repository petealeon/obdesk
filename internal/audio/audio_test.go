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

const testDump = `007:output[0].level=0..255 (255)
 012:server.device=0(Realtek ALC257)
 013:server.device=1(Native Instruments Komplete Audio 1)
 014:server.device=2(ThinkPad Dock U)
`

func TestParseServerDevices(t *testing.T) {
	got := parseServerDevices(testDump)
	want := []Device{
		{Name: "0", Display: "Realtek ALC257", Physical: true},
		{Name: "1", Display: "Native Instruments Komplete Audio 1", Physical: true},
		{Name: "2", Display: "ThinkPad Dock U", Physical: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseServerDevices() = %#v, want %#v", got, want)
	}
}

func TestPhysicalDevicesFallback(t *testing.T) {
	paths := []string{
		"/dev/audio0",
		"/dev/audio1",
		"/dev/audio2",
		"/dev/audio3", // stale node with no dmesg entry
	}

	got := physicalDevices("2", testDmesg, paths)
	want := []Device{
		{Name: "0", Display: "Intel 200 Series HD Audio", Physical: true},
		{Name: "1", Display: "Native Instruments Komplete Audio 1", Physical: true},
		{Name: "2", Display: "Generic ThinkPad Dock USB Audio", Selected: true, Physical: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("physicalDevices() = %#v, want %#v", got, want)
	}
}

func TestShouldRestoreDevice(t *testing.T) {
	s := State{Devices: []Device{
		{Name: "0", Display: "Internal", Selected: true},
		{Name: "2", Display: "ThinkPad Dock U"},
	}}

	for _, tc := range []struct {
		name      string
		preferred string
		want      bool
	}{
		{"preferred selected", "0", false},
		{"preferred present but not selected", "2", true},
		{"preferred absent", "3", false},
		{"no preference", "", false},
	} {
		if got := shouldRestoreDevice(s, tc.preferred); got != tc.want {
			t.Fatalf("shouldRestoreDevice(%q) = %v, want %v", tc.preferred, got, tc.want)
		}
	}
}

func TestStateChanged(t *testing.T) {
	base := State{
		Devices:     []Device{{Name: "0", Display: "Internal", Selected: true}},
		OutputLevel: 0.5,
	}

	same := base
	same.Updated = base.Updated.Add(1)
	if stateChanged(base, same) {
		t.Fatal("identical state reported as changed")
	}

	volume := base
	volume.OutputLevel = 0.6
	if !stateChanged(base, volume) {
		t.Fatal("volume change not detected")
	}

	device := base
	device.Devices = append(device.Devices, Device{Name: "1", Display: "Dock"})
	if !stateChanged(base, device) {
		t.Fatal("device change not detected")
	}

	active := base
	active.Apps = []App{{Name: "Firefox", Level: 0.5, Active: true}}
	if !stateChanged(base, active) {
		t.Fatal("app activity change not detected")
	}
}

func TestAppNameMatchesSndiod(t *testing.T) {
	for in, want := range map[string]string{
		"firefox":                            "firefox",
		"Firefox":                            "firefox",
		"mpv-player":                         "mpvplayer",
		"A_Very_Long_Name_That_Is_Truncated": "averylongnameth",
		"123":                                "noname",
	} {
		if got := appName(in); got != want {
			t.Fatalf("appName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAppNamesFromFstat(t *testing.T) {
	out := `USER CMD PID FD MOUNT INUM MODE SZ|DV R/W
peter sndiod 100 3 /tmp/sndio 12 srwxr-xr-x 0
peter firefox 4711 9 /tmp/sndio 19 srwxr-xr-x 0
peter Firefox 4712 9 /tmp/sndio 19 srwxr-xr-x 0
peter sndioctl 4800 5 /tmp/sndio 19 srwxr-xr-x 0
`
	got := appNamesFromFstat(out)
	if !got["firefox"] {
		t.Fatalf("fstat names = %#v, want firefox", got)
	}
	if len(got) != 1 {
		t.Fatalf("fstat names = %#v, want only firefox", got)
	}
}

func TestSetPhysicalDeviceRejectsUnknown(t *testing.T) {
	p := New()
	if err := p.SetPhysicalDevice("9"); err == nil {
		t.Fatal("SetPhysicalDevice accepted an unknown device")
	}
}

func TestSetVolumeTarget(t *testing.T) {
	p := New()
	p.state.Apps = []App{{Name: "Firefox", Level: 0.5, Active: true}}
	p.state.VolumeTarget = MasterTarget

	if err := p.SetVolumeTarget("Firefox"); err != nil {
		t.Fatalf("SetVolumeTarget(Firefox): %v", err)
	}
	if got := p.State().VolumeTarget; got != "Firefox" {
		t.Fatalf("VolumeTarget = %q, want Firefox", got)
	}

	p.state.Apps = append(p.state.Apps, App{Name: "Stale", Level: 0.25})
	if err := p.SetVolumeTarget("Stale"); err == nil {
		t.Fatal("SetVolumeTarget accepted an inactive app")
	}
	if err := p.SetVolumeTarget("NoSuchApp"); err == nil {
		t.Fatal("SetVolumeTarget accepted an unknown app")
	}
	if err := p.SetVolumeTarget(MasterTarget); err != nil {
		t.Fatalf("SetVolumeTarget(Master): %v", err)
	}
	if got := p.State().VolumeTarget; got != MasterTarget {
		t.Fatalf("VolumeTarget = %q, want Master", got)
	}
}
