package audio

import (
	"reflect"
	"testing"
)

const testDmesg = `azalia0 at pci0 dev 31 function 3 "Intel 200 Series HD Audio" rev 0x21: msi
azalia0: codecs: Realtek ALC257, Intel/0x280b, using Realtek ALC257
audio0 at azalia0
uaudio0 at uhub3 port 3 configuration 1 interface 1 "Native Instruments Komplete Audio 1" rev 2.00/0.13 addr 5
uaudio0: class v1, full-speed, sync, channels: 2 play, 2 rec, 4 ctls
audio1 at uaudio0
uaudio1 at uhub3 port 4 configuration 1 interface 1 "Generic ThinkPad Dock USB Audio" rev 2.00/0.12 addr 6
uaudio1: class v1, full-speed, sync, channels: 2 play, 2 rec, 4 ctls
audio2 at uaudio1
`

func TestParseServerDevices(t *testing.T) {
	got := parseServerDevices(`007:output[0].level=0..255 (255)
 012:server.device=0(Realtek ALC257)
 013:server.device=1(Native Instruments Komplete Audio 1)
 014:server.device=2(ThinkPad Dock U)
 015:server.device=3
`)
	want := []Device{
		{Name: "0", Display: "Realtek ALC257"},
		{Name: "1", Display: "Native Instruments Komplete Audio 1"},
		{Name: "2", Display: "ThinkPad Dock U"},
		{Name: "3", Display: ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseServerDevices() = %#v, want %#v", got, want)
	}
}

func TestMergeDevicesDropsDetachedAndFillsDisplay(t *testing.T) {
	parsed := []Device{
		{Name: "0", Display: "Realtek ALC257"},
		{Name: "1", Display: "Native Instruments Komplete Audio 1"},
		{Name: "2", Display: "ThinkPad Dock U"},
		{Name: "3", Display: ""},
	}
	got := mergeDevices(parsed, parseDmesg(testDmesg), true)
	want := []Device{
		{Name: "0", Display: "Realtek ALC257"},
		{Name: "1", Display: "Native Instruments Komplete Audio 1"},
		{Name: "2", Display: "ThinkPad Dock U"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeDevices() = %#v, want %#v", got, want)
	}
}

func TestMergeDevicesUsesDmesgForRepluggedEmptyDisplay(t *testing.T) {
	dmesg := testDmesg + `uaudio1 detached
uaudio1 at uhub3 port 4 configuration 1 interface 1 "Generic ThinkPad Dock USB Audio" rev 2.00/0.12 addr 7
audio2 at uaudio1
`
	got := mergeDevices([]Device{{Name: "2", Display: ""}}, parseDmesg(dmesg), true)
	want := []Device{{Name: "2", Display: "Generic ThinkPad Dock USB Audio"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeDevices(replugged) = %#v, want %#v", got, want)
	}
}

func TestMergeDevicesSkipsDetached(t *testing.T) {
	dmesg := testDmesg + "uaudio1 detached\n"
	got := mergeDevices([]Device{{Name: "2", Display: "ThinkPad Dock U"}}, parseDmesg(dmesg), true)
	if len(got) != 0 {
		t.Fatalf("mergeDevices(detached) = %#v, want empty", got)
	}
}

func TestShouldRestoreDevice(t *testing.T) {
	devices := []Device{
		{Name: "0", Display: "Internal", Selected: true},
		{Name: "2", Display: "ThinkPad Dock U"},
	}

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
		if got := shouldRestoreDevice(devices, tc.preferred); got != tc.want {
			t.Fatalf("shouldRestoreDevice(%q) = %v, want %v", tc.preferred, got, tc.want)
		}
	}
}

func TestStateChanged(t *testing.T) {
	base := State{
		Devices:      []Device{{Name: "0", Display: "Internal", Selected: true}},
		OutputLevel:  0.5,
		VolumeTarget: MasterTarget,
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
	device.Devices = append([]Device(nil), base.Devices...)
	device.Devices = append(device.Devices, Device{Name: "1", Display: "Dock"})
	if !stateChanged(base, device) {
		t.Fatal("device change not detected")
	}

	app := base
	app.Apps = []App{{Name: "firefox", Level: 0.5}}
	if !stateChanged(base, app) {
		t.Fatal("app change not detected")
	}

	target := base
	target.VolumeTarget = "firefox"
	if !stateChanged(base, target) {
		t.Fatal("target change not detected")
	}
}

func TestAppNameMatchesSndiod(t *testing.T) {
	for in, want := range map[string]string{
		"firefox":                            "firefox",
		"Firefox":                            "firefox",
		"mpv-player":                         "mpvplayer",
		"A_Very_Long_Name_That_Is_Truncated": "averylongna",
		"123":                                "noname",
	} {
		if got := appName(in); got != want {
			t.Fatalf("appName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProcessNames(t *testing.T) {
	out := "firefox\nFirefox\nsndioctl\nobhold\nmpv\n"
	got := processNames(out)
	if !got["firefox"] || !got["mpv"] {
		t.Fatalf("processNames = %#v, want firefox and mpv", got)
	}
	if got["sndioctl"] || got["obhold"] {
		t.Fatalf("processNames should exclude plumbing: %#v", got)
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
	p.state.Apps = []App{{Name: "firefox", Level: 0.5}}
	p.state.VolumeTarget = MasterTarget

	if err := p.SetVolumeTarget("firefox"); err != nil {
		t.Fatalf("SetVolumeTarget(firefox): %v", err)
	}
	if got := p.State().VolumeTarget; got != "firefox" {
		t.Fatalf("VolumeTarget = %q, want firefox", got)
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
