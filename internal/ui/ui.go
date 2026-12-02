// Package ui renders audio and display state into xmenu input and HUD text.
package ui

import (
	"fmt"
	"strings"

	"obdesk/internal/audio"
	"obdesk/internal/display"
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

// heading draws a border around a non-actionable section label. xmenu has no
// per-row styling, so the border has to be part of the label itself.
func heading(label string) string {
	return line("[ "+label+" ]", "act:none")
}

func indentedHeading(label string) string {
	return line("   [ "+label+" ]", "act:none")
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

	out = append(out, heading("Output Device"))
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
	out = append(out, heading("Master"))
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
	out = append(out, heading("Applications"))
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

// DisplayMenu returns an xmenu specification for the current display state.
//
// The header lists connected outputs, marking the base (primary) output. Each
// output then gets its placement rows and the resolution rows that make sense
// for the device. Resolution rows are generated from advertised modes, so a
// 1080p television shows 1080p and 720p while a 4K panel also shows 4K.
func DisplayMenu(s display.State) string {
	var out []string

	out = append(out, heading("Display"))
	if len(s.Outputs) == 0 {
		out = append(out, line("   no displays connected", "act:none"))
	}
	for i, o := range s.Outputs {
		marker := "   "
		if o.Name == s.Base {
			marker = ">> "
		}
		label := fmt.Sprintf("%d. %s%s (%s)  %s", i+1, marker, o.Name,
			outputRole(o.Name), displaySummary(s, o))
		out = append(out, line(label, "act:none"))
	}

	internal, hasInternal := display.Internal(s)
	internalOn := hasInternal && internal.Enabled

	for _, o := range s.Outputs {
		out = append(out, "")
		out = append(out, heading(o.Name+" ("+outputRole(o.Name)+")"))
		blocker := display.TurnOffBlocker(s, o.Name)

		switch {
		case hasInternal && o.Name == internal.Name:
			out = addOnOff(out, o, blocker)
		case o.Name == s.Base && !internalOn:
			out = addBaseOff(out, o, blocker)
		default:
			out = addPositions(out, s, o, blocker)
		}
		out = addResolutions(out, s, o)
	}

	if s.Err != "" {
		out = append(out, "")
		out = append(out, line("Error: "+s.Err, "act:none"))
	}

	return strings.Join(out, "\n") + "\n"
}

func outputRole(name string) string {
	if display.IsInternal(name) {
		return "laptop"
	}
	return "external"
}

func displayName(s display.State, name string) string {
	if name == "" {
		return "base"
	}
	return name
}

func displaySummary(s display.State, o display.Output) string {
	if !o.Enabled {
		return "off"
	}
	var parts []string
	if m, ok := display.CurrentMode(o); ok {
		parts = append(parts, fmt.Sprintf("%dx%d %sHz", m.Width, m.Height, display.RateLabel(m.Rate)))
	} else {
		parts = append(parts, "on")
	}
	if o.Primary {
		parts = append(parts, "primary")
	}
	if o.Name != s.Base {
		switch o.Position {
		case display.PosMirror:
			parts = append(parts, "mirror "+displayName(s, s.Base))
		case display.PosLeft, display.PosRight, display.PosAbove:
			parts = append(parts, o.Position)
		}
	}
	return strings.Join(parts, " ")
}

func addOnOff(out []string, o display.Output, blocker string) []string {
	onMark, offMark := "   ", "   "
	if o.Enabled {
		onMark = ">> "
	} else {
		offMark = ">> "
	}
	out = append(out, line(onMark+"On", "act:pos:"+o.Name+":on"))
	if blocker != "" && o.Enabled {
		out = append(out, line(offMark+"Off ("+blocker+")", "act:none"))
	} else {
		out = append(out, line(offMark+"Off", "act:pos:"+o.Name+":off"))
	}
	return out
}

func addBaseOff(out []string, o display.Output, blocker string) []string {
	if blocker != "" {
		out = append(out, line("   Off ("+blocker+")", "act:none"))
	} else {
		out = append(out, line("   Off", "act:pos:"+o.Name+":off"))
	}
	return out
}

func addPositions(out []string, s display.State, o display.Output, blocker string) []string {
	base := displayName(s, s.Base)
	out = append(out, positionRow(o, display.PosOff, "Off", blocker))
	out = append(out, positionRow(o, display.PosLeft, "Left of "+base, ""))
	out = append(out, positionRow(o, display.PosRight, "Right of "+base, ""))
	out = append(out, positionRow(o, display.PosAbove, "Above "+base, ""))
	if o.Name != s.Base {
		out = append(out, positionRow(o, display.PosMirror, "Mirror "+base, ""))
	}
	return out
}

func positionRow(o display.Output, value, label, blocker string) string {
	mark := "   "
	if o.Position == value {
		mark = ">> "
	}
	if value == display.PosOff && blocker != "" {
		return line(mark+label+" ("+blocker+")", "act:none")
	}
	return line(mark+label, "act:pos:"+o.Name+":"+value)
}

func addResolutions(out []string, s display.State, o display.Output) []string {
	out = append(out, indentedHeading("Resolution"))
	if o.Enabled && o.Position == display.PosMirror {
		out = append(out, line("     follows "+displayName(s, s.Base), "act:none"))
		return out
	}
	choices := display.Choices(o)
	if len(choices) == 0 {
		out = append(out, line("     no modes reported", "act:none"))
		return out
	}

	sel, hasSel := selectionMode(o)
	if !hasSel {
		sel = display.Mode{Width: choices[0].Width, Height: choices[0].Height, Rate: choices[0].Rate}
		hasSel = true
	}
	for _, c := range choices {
		mark := "   "
		if choiceMatches(c, sel) {
			mark = ">> "
		}
		action := fmt.Sprintf("act:mode:%s:%dx%d:%s", o.Name, c.Width, c.Height, display.RateArg(c.Rate))
		out = append(out, line(mark+c.Label(), action))
	}
	return out
}

func selectionMode(o display.Output) (display.Mode, bool) {
	if o.Enabled {
		return display.CurrentMode(o)
	}
	if o.ModePref != nil {
		return display.Mode{
			Width:  o.ModePref.Width,
			Height: o.ModePref.Height,
			Rate:   o.ModePref.Rate,
		}, true
	}
	return display.Mode{}, false
}

func choiceMatches(c display.ModeChoice, m display.Mode) bool {
	if c.Width != m.Width || c.Height != m.Height {
		return false
	}
	diff := c.Rate - m.Rate
	if diff < 0 {
		diff = -diff
	}
	return diff <= 0.5
}
