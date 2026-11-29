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
	return strings.TrimSpace(s)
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

// Menu returns an xmenu specification for the current audio state.
func Menu(s audio.State) string {
	var out []string

	device := "unknown"
	for _, d := range s.Devices {
		if d.Selected {
			device = d.Name
			if d.Display != "" {
				device += " (" + d.Display + ")"
			}
		}
	}

	status := fmt.Sprintf("Audio  %s  %d%%", device, pct(s.OutputLevel))
	if s.OutputMute {
		status += "  MUTED"
	}
	out = append(out, line(status, "act:none"))

	if s.Err != "" {
		out = append(out, line("Error: "+s.Err, "act:none"))
	}

	out = append(out, "")

	out = append(out, line("Output device", "act:none"))
	if len(s.Devices) == 0 {
		out = append(out, "\t"+line("none discovered", "act:none"))
	}
	for _, d := range s.Devices {
		marker := "  "
		if d.Selected {
			marker = "> "
		}
		label := marker + "Device " + d.Name
		if d.Display != "" {
			label += " - " + d.Display
		}
		out = append(out, "\t"+line(label, "act:device:"+d.Name))
	}
	if len(s.Devices) < 2 {
		out = append(out, "\t"+line("run tools/setup-sndiod.sh once", "act:none"))
	}

	out = append(out, "")
	out = append(out, line("Master volume", ""))
	out = append(out, line("  -5%", "act:vol:-0.05"))
	out = append(out, line("  +5%", "act:vol:+0.05"))
	for _, v := range []int{0, 25, 50, 75, 100} {
		out = append(out, line(fmt.Sprintf("  Set %d%%", v), fmt.Sprintf("act:volset:%.2f", float64(v)/100)))
	}
	muteLabel := "  Mute"
	if s.OutputMute {
		muteLabel = "  Unmute"
	}
	out = append(out, line(muteLabel, "act:mute"))

	out = append(out, "")
	out = append(out, line("Input", ""))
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
	out = append(out, line(fmt.Sprintf("Applications (%d)", len(s.Apps)), ""))
	if len(s.Apps) == 0 {
		out = append(out, line("  none seen yet", "act:none"))
	}
	for _, app := range s.Apps {
		out = append(out, line(fmt.Sprintf("  %s %d%%", app.Name, pct(app.Level)), ""))
		out = append(out, "\t"+line("    -5%", "act:app:"+app.Name+":-0.05"))
		out = append(out, "\t"+line("    +5%", "act:app:"+app.Name+":+0.05"))
	}

	out = append(out, "")
	out = append(out, line("Details", ""))
	for _, raw := range s.Raw {
		out = append(out, "\t"+line("  "+raw, "act:none"))
	}
	if len(s.Raw) == 0 {
		out = append(out, "\t"+line("  no controls", "act:none"))
	}

	return strings.Join(out, "\n") + "\n"
}

// HUD returns a compact frame. obhud treats a blank line as end-of-frame.
func HUD(s audio.State) string {
	device := "unknown"
	for _, d := range s.Devices {
		if d.Selected {
			device = d.Display
			if device == "" {
				device = "Device " + d.Name
			}
		}
	}

	status := "MUTED"
	if !s.OutputMute {
		status = fmt.Sprintf("%d%%", pct(s.OutputLevel))
	}
	line := fmt.Sprintf("AUDIO  %s  %s", device, status)
	if s.RecordEnabled {
		line += "  REC ON"
	}
	lines := []string{line}

	if len(s.Apps) > 0 {
		var apps []string
		for i, app := range s.Apps {
			if i >= 4 {
				break
			}
			apps = append(apps, fmt.Sprintf("%s %d%%", app.Name, pct(app.Level)))
		}
		lines = append(lines, "APPS   "+strings.Join(apps, "  "))
	}
	if s.Err != "" {
		lines = append(lines, "ERROR  "+s.Err)
	}
	return strings.Join(lines, "\n") + "\n\n"
}
