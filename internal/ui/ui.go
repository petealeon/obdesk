// Package ui renders the audio state into xmenu input and HUD text.
package ui

import (
	"fmt"
	"strings"

	"obdesk/internal/audio"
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

// Menu returns an xmenu specification for the current audio state.
//
// The layout follows the main overlay: AUDIO, Master, Applications, Output
// Device, Input, then a Details submenu. Device labels carry their sndiod index
// in brackets, and the global cwm bindings offer one-key switching with
// Super+0..3; inside xmenu, digits highlight and Enter activates.
func Menu(s audio.State) string {
	var out []string

	status := fmt.Sprintf("%d%%", pct(s.OutputLevel))
	if s.OutputMute {
		status = "MUTED"
	}

	out = append(out, line("AUDIO", "act:none"))
	if s.Err != "" {
		out = append(out, line("Error: "+s.Err, "act:none"))
	}

	marker := "  "
	if target(s) == audio.MasterTarget {
		marker = "> "
	}
	out = append(out, line(marker+"Master: "+status+"  <- volume keys", "act:target:master"))
	out = append(out, line("  -", "act:vol:-0.05"))
	out = append(out, line("  +", "act:vol:+0.05"))
	out = append(out, line("  Quick:", "act:none"))
	for _, v := range []int{25, 50, 75, 100} {
		out = append(out, line(fmt.Sprintf("  %d%%", v), fmt.Sprintf("act:volset:%.2f", float64(v)/100)))
	}
	muteLabel := "  Mute"
	if s.OutputMute {
		muteLabel = "  Unmute"
	}
	out = append(out, line(muteLabel, "act:mute"))

	out = append(out, "")
	out = append(out, line("Applications", "act:none"))
	if len(s.Apps) == 0 {
		out = append(out, line("  none seen yet", "act:none"))
	}
	for _, app := range s.Apps {
		appMarker := "  "
		if target(s) == app.Name {
			appMarker = "> "
		}
		state := "idle"
		if app.Active {
			state = "playing"
		}
		label := appMarker + fmt.Sprintf("%s  %d%%  (%s)", app.Name, pct(app.Level), state)
		action := "act:target:app:" + app.Name
		if !app.Active {
			// Stale sndiod controls cannot become the volume-key target;
			// their -5%/+5% submenu still adjusts the control directly.
			action = "act:none"
		}
		out = append(out, line(label, action))
		out = append(out, "\t"+line("-5%", "act:app:"+app.Name+":-0.05"))
		out = append(out, "\t"+line("+5%", "act:app:"+app.Name+":+0.05"))
	}
	out = append(out, line("  < marks the volume-key target", "act:none"))

	out = append(out, "")
	out = append(out, line("Output Device", "act:none"))
	if len(s.Devices) == 0 {
		out = append(out, line("  no output devices discovered", "act:none"))
	}
	for _, d := range s.Devices {
		name := d.Display
		if name == "" {
			name = "Device " + d.Name
		}
		label := fmt.Sprintf("  [%s] %s - %s", d.Name, d.Name, name)
		if d.Selected {
			label = fmt.Sprintf("> %s - %s <", d.Name, name)
		}
		out = append(out, line(label, "act:device:"+d.Name))
	}
	if len(s.Devices) > 0 {
		out = append(out, line("  n - next output device", "act:device:next"))
		out = append(out, line("  Super+0..3: direct switch; digits here + Enter", "act:none"))
	}
	if len(s.Devices) < 2 {
		out = append(out, line("  run tools/setup-sndiod.sh once", "act:none"))
	}

	out = append(out, "")
	out = append(out, line("Input", "act:none"))
	if _, ok := s.Controls["input.level"]; ok {
		out = append(out, line(fmt.Sprintf("  Level %d%%", pct(s.InputLevel)), "act:none"))
		out = append(out, line("  -5%", "act:input:-0.05"))
		out = append(out, line("  +5%", "act:input:+0.05"))
	} else {
		out = append(out, line("  level not exposed by sndiod", "act:none"))
	}
	if _, ok := s.Controls["input.mute"]; ok {
		inputMute := "  Mute input"
		if s.InputMute {
			inputMute = "  Unmute input"
		}
		out = append(out, line(inputMute, "act:inputmute"))
	} else {
		out = append(out, line("  mute not exposed by sndiod", "act:none"))
	}
	rec := "off (kern.audio.record=0)"
	if s.RecordEnabled {
		rec = "enabled"
	}
	out = append(out, line("  Recording "+rec, "act:none"))

	out = append(out, "")
	out = append(out, line("Details >", "act:none"))
	for _, raw := range s.Raw {
		out = append(out, "\t"+line(raw, "act:none"))
	}
	if len(s.Raw) == 0 {
		out = append(out, "\t"+line("no controls", "act:none"))
	}

	return strings.Join(out, "\n") + "\n"
}

// HUD returns exactly one compact frame line. obhud treats a blank line as
// end-of-frame, so the extra blank line is part of the protocol, not a second
// visible line. Only apps with a live sndio stream are shown; sndiod keeps
// controls for applications that exited.
func HUD(s audio.State) string {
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

	var active []audio.App
	for _, app := range s.Apps {
		if app.Active {
			active = append(active, app)
		}
	}
	chosen := ""
	if target(s) != audio.MasterTarget {
		for _, app := range active {
			if app.Name == target(s) {
				chosen = app.Name
				break
			}
		}
	}
	if chosen == "" && len(active) > 0 {
		chosen = active[0].Name
	}
	if chosen != "" {
		marker := ""
		if target(s) == chosen {
			marker = "< "
		}
		for _, app := range active {
			if app.Name == chosen {
				text += " " + marker + fmt.Sprintf("%s %d%%", app.Name, pct(app.Level))
				break
			}
		}
	}
	if s.Err != "" {
		text += " ERROR " + s.Err
	}
	return clean(text) + "\n\n"
}
