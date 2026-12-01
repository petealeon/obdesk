// Package ui renders the audio state into xmenu input and HUD text.
package ui

import (
	"fmt"
	"strings"

	"obdesk/internal/audio"
	"obdesk/internal/launch"
)

func clean(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	// Keep leading spaces: they are the visual markers in xmenu labels.
	return strings.TrimRight(s, " \r\n")
}

func pct(v float64) int {
	n := int(v*100 + 0.5)
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

func line(label, action string) string {
	if action == "" {
		return clean(label)
	}
	return clean(label) + "\t" + action
}

func target(s audio.State) string {
	if s.VolumeTarget == "" {
		return audio.MasterTarget
	}
	return s.VolumeTarget
}

func selectedDevice(s audio.State) (audio.Device, bool) {
	for _, d := range s.Devices {
		if d.Selected {
			return d, true
		}
	}
	return audio.Device{}, false
}

func appLabel(name string) string {
	return launch.Label(name)
}

// Menu returns an xmenu specification for the current audio state.
//
// The order is fixed: output devices first (numbered from 1), then Master,
// then applications that are currently live. The selected output uses
// ">> ... <<" and the current volume target uses ">>". sndiod index N is in
// the action, not the label, so renumbering the visible list never changes
// which device is switched.
func Menu(s audio.State) string {
	var out []string

	out = append(out, line("Output Device", "act:none"))
	if len(s.Devices) == 0 {
		out = append(out, line("  none connected", "act:none"))
	}
	for i, d := range s.Devices {
		name := d.Display
		if name == "" {
			name = "Device " + d.Name
		}
		if d.Selected {
			label := fmt.Sprintf("%d. >> %s <<", i+1, name)
			out = append(out, line(label, "act:device:"+d.Name))
		} else {
			label := fmt.Sprintf("%d.    %s", i+1, name)
			out = append(out, line(label, "act:device:"+d.Name))
		}
	}

	out = append(out, "")
	out = append(out, line("Master", "act:none"))
	marker := "   "
	if target(s) == audio.MasterTarget {
		marker = ">> "
	}
	status := fmt.Sprintf("%d%%", pct(s.OutputLevel))
	if s.OutputMute {
		status = "MUTED"
	}
	out = append(out, line(fmt.Sprintf("%sMaster  %s", marker, status), "act:target:master"))
	out = append(out, line("     -", "act:master:-0.05"))
	out = append(out, line("     +", "act:master:+0.05"))
	mute := "Mute"
	if s.OutputMute {
		mute = "Unmute"
	}
	out = append(out, line("     "+mute, "act:mute"))

	out = append(out, "")
	out = append(out, line("Applications", "act:none"))
	if len(s.Apps) == 0 {
		out = append(out, line("   none playing", "act:none"))
	}
	for _, app := range s.Apps {
		marker := "   "
		if target(s) == app.Name {
			marker = ">> "
		}
		label := fmt.Sprintf("%s%-12s %3d%%", marker, appLabel(app.Name), pct(app.Level))
		out = append(out, line(label, "act:target:app:"+app.Name))
	}

	if s.Err != "" {
		out = append(out, "")
		out = append(out, line("Error: "+s.Err, "act:none"))
	}

	return strings.Join(out, "\n") + "\n"
}

// HUD returns a compact frame for obhud. The optional extra line is used for
// launch notices ("Opening Firefox"). obhud treats a blank line as
// end-of-frame, so the extra blank line is part of the protocol.
//
// If the volume target is an app, only that app is shown. If the target is
// Master, every live app is shown compactly. sndiod keeps controls for
// applications that exited; audio.State.Apps already contains only processes
// that are still running.
func HUD(s audio.State, extra string) string {
	deviceName := "unknown"
	if d, ok := selectedDevice(s); ok {
		deviceName = d.Display
		if deviceName == "" {
			deviceName = "Device " + d.Name
		}
	}

	status := fmt.Sprintf("%d%%", pct(s.OutputLevel))
	if s.OutputMute {
		status = "MUTED"
	}
	text := fmt.Sprintf("Audio %s %s", deviceName, status)

	if target(s) != audio.MasterTarget {
		for _, app := range s.Apps {
			if app.Name == target(s) {
				text += fmt.Sprintf(" < %s %d%%", appLabel(app.Name), pct(app.Level))
				break
			}
		}
	} else {
		var parts []string
		for _, app := range s.Apps {
			parts = append(parts, fmt.Sprintf("%s %d%%", appLabel(app.Name), pct(app.Level)))
		}
		if len(parts) > 0 {
			text += " " + strings.Join(parts, ", ")
		}
	}
	if s.Err != "" {
		text += " ERROR " + s.Err
	}

	out := clean(text) + "\n"
	if extra != "" {
		out += clean(extra) + "\n"
	}
	return out + "\n"
}
