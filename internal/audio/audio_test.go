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
}

func TestSetPhysicalDeviceRejectsUnknown(t *testing.T) {
	p := New()
	if err := p.SetPhysicalDevice("9"); err == nil {
		t.Fatal("SetPhysicalDevice accepted an unknown device")
	}
}

func TestSetVolumeTarget(t *testing.T) {
	p := New()
	p.state.Apps = []App{{Name: "Firefox", Level: 0.5}}
	p.state.VolumeTarget = MasterTarget

	if err := p.SetVolumeTarget("Firefox"); err != nil {
		t.Fatalf("SetVolumeTarget(Firefox): %v", err)
	}
	if got := p.State().VolumeTarget; got != "Firefox" {
		t.Fatalf("VolumeTarget = %q, want Firefox", got)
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
