// Package audio translates sndio controls into a small state model.
//
// It deliberately shells out to sndioctl instead of linking libsndio: the
// supported operations are all exposed by sndioctl, and using a process keeps
// the Go side cgo-free and easy to cross-compile.
package audio

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Device is one physical audio device exposed as /dev/audioN.
type Device struct {
	Name     string `json:"name"`
	Display  string `json:"display"`
	Selected bool   `json:"selected"`
	Physical bool   `json:"physical"`
}

// App is one per-application playback volume exposed by sndiod.
type App struct {
	Name     string    `json:"name"`
	Level    float64   `json:"level"`
	LastSeen time.Time `json:"last_seen"`
}

// State is the snapshot consumed by the menu and the HUD.
type State struct {
	Devices       []Device          `json:"devices"`
	OutputLevel   float64           `json:"output_level"`
	OutputMute    bool              `json:"output_mute"`
	InputLevel    float64           `json:"input_level"`
	InputMute     bool              `json:"input_mute"`
	Apps          []App             `json:"apps"`
	RecordEnabled bool              `json:"record_enabled"`
	Controls      map[string]string `json:"controls"`
	Raw           []string          `json:"raw"`
	Err           string            `json:"error,omitempty"`
	Updated       time.Time         `json:"updated"`
}

// Provider owns the current audio state and the sndioctl monitor process.
type Provider struct {
	mu        sync.RWMutex
	refreshMu sync.Mutex
	state     State
	onChange  func()
	stop      chan struct{}
	closeOnce sync.Once
}

var (
	appControlRE   = regexp.MustCompile(`^app/([A-Za-z0-9]+)\.level$`)
	safeValueRE    = regexp.MustCompile(`^[A-Za-z0-9_.:+\-!]+$`)
	safeControlRE  = regexp.MustCompile(`^[A-Za-z0-9_./\[\]-]+$`)
	audioAtRE      = regexp.MustCompile(`^audio([0-9]+) at ([A-Za-z0-9]+)`)
	uaudioDescRE   = regexp.MustCompile(`^(uaudio[0-9]+) at .*"([^"]+)"`)
	deviceNumberRE = regexp.MustCompile(`^[0-9]+$`)
)

// New returns a provider with an empty state.
func New() *Provider {
	return &Provider{
		stop: make(chan struct{}),
		state: State{
			Controls: map[string]string{},
		},
	}
}

// State returns a copy of the current snapshot.
func (p *Provider) State() State {
	p.mu.RLock()
	defer p.mu.RUnlock()

	s := p.state
	s.Devices = append([]Device(nil), s.Devices...)
	s.Apps = append([]App(nil), s.Apps...)
	s.Raw = append([]string(nil), s.Raw...)
	if s.Controls != nil {
		controls := make(map[string]string, len(s.Controls))
		for k, v := range s.Controls {
			controls[k] = v
		}
		s.Controls = controls
	}
	return s
}

// SetChangeHook registers a callback invoked after every successful refresh.
func (p *Provider) SetChangeHook(fn func()) {
	p.mu.Lock()
	p.onChange = fn
	p.mu.Unlock()
}

// Close stops the monitor process.
func (p *Provider) Close() {
	p.closeOnce.Do(func() { close(p.stop) })
}

func run(args ...string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("empty command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// leading returns the numeric/token part of a sndioctl value, dropping the
// display string in parentheses and selector tails after a comma.
func leading(s string) string {
	if i := strings.IndexAny(s, "(, \t"); i >= 0 {
		return s[:i]
	}
	return s
}

func parseFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(leading(strings.TrimSpace(s)), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseBool(s string) bool {
	v, err := strconv.Atoi(leading(strings.TrimSpace(s)))
	return err == nil && v != 0
}

func audioNumber(base string) string {
	if !strings.HasPrefix(base, "audio") {
		return ""
	}
	n := strings.TrimPrefix(base, "audio")
	if n == "" {
		return ""
	}
	for _, r := range n {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return n
}

// parseServerDevices reads sndioctl -d lines such as
// "server.device=2(ThinkPad Dock U)". The number is sndiod's selector index,
// which matches the order of -f rsnd/N flags, so it is also the device to pass
// back to sndioctl when switching.
func parseServerDevices(dump string) []Device {
	var devices []Device
	for _, line := range strings.Split(dump, "\n") {
		const marker = "server.device="
		i := strings.Index(line, marker)
		if i < 0 {
			continue
		}
		rest := strings.TrimSpace(line[i+len(marker):])
		name := leading(rest)
		if name == "" {
			continue
		}
		display := ""
		if j := strings.Index(rest, "("); j >= 0 && strings.HasSuffix(rest, ")") {
			display = rest[j+1 : len(rest)-1]
		}
		devices = append(devices, Device{
			Name:     name,
			Display:  friendlyDisplay("", display),
			Physical: true,
		})
	}
	return devices
}

func numericLess(a, b string) bool {
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	if aerr == nil && berr == nil {
		return ai < bi
	}
	return a < b
}

// friendlyDisplay keeps the menu short while still using the kernel device
// number for switching. dmesg descriptions are the authoritative source.
func friendlyDisplay(parent, description string) string {
	lower := strings.ToLower(description)
	switch {
	case strings.Contains(lower, "thinkpad dock"):
		return "Dock"
	case strings.Contains(lower, "komplete audio"):
		return "USB audio interface"
	case strings.Contains(lower, "usb audio"):
		return "USB audio"
	case strings.Contains(lower, "realtek") || strings.Contains(lower, "alc") ||
		strings.Contains(lower, "azalia") || strings.Contains(lower, "internal"):
		return "Internal"
	}
	lowerParent := strings.ToLower(parent)
	if strings.HasPrefix(lowerParent, "azalia") || strings.HasPrefix(lowerParent, "hda") {
		return "Internal"
	}
	if description != "" {
		return description
	}
	return parent
}

// physicalDevices lists attached /dev/audioN devices. When dmesg is readable
// it is used to drop stale device nodes and to supply human-friendly labels.
func physicalDevices(selected, dmesg string, paths []string) []Device {
	present := map[string]bool{}
	for _, path := range paths {
		if n := audioNumber(filepath.Base(path)); n != "" {
			present[n] = true
		}
	}

	descriptions := map[string]string{}
	parents := map[string]string{}
	for _, line := range strings.Split(dmesg, "\n") {
		line = strings.TrimSpace(line)
		if m := uaudioDescRE.FindStringSubmatch(line); m != nil {
			descriptions[m[1]] = m[2]
		}
	}
	for _, line := range strings.Split(dmesg, "\n") {
		line = strings.TrimSpace(line)
		if m := audioAtRE.FindStringSubmatch(line); m != nil {
			parents[m[1]] = m[2]
		}
	}

	numbers := make([]string, 0, len(present))
	if len(parents) > 0 {
		for n := range parents {
			if present[n] {
				numbers = append(numbers, n)
			}
		}
	} else {
		for n := range present {
			numbers = append(numbers, n)
		}
	}
	sort.Slice(numbers, func(i, j int) bool { return numericLess(numbers[i], numbers[j]) })

	devices := make([]Device, 0, len(numbers))
	for _, n := range numbers {
		parent := parents[n]
		display := friendlyDisplay(parent, descriptions[parent])
		if display == "" {
			display = "audio" + n
		}
		devices = append(devices, Device{
			Name:     n,
			Display:  display,
			Selected: n == selected,
			Physical: true,
		})
	}
	return devices
}

// SetPhysicalDevice switches sndiod's current device without restarting it, so
// running programs keep their connection and volume keys follow the new output.
func (p *Provider) SetPhysicalDevice(name string) error {
	if !deviceNumberRE.MatchString(name) {
		return fmt.Errorf("invalid device %q", name)
	}
	found := false
	for _, d := range p.State().Devices {
		if d.Name == name && d.Physical {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unknown device %q", name)
	}

	if _, err := run("sndioctl", "-q", "server.device="+name); err != nil {
		return err
	}
	return p.Refresh()
}

// stateChanged reports whether a refresh produced anything the HUD cares
// about. Polling for hotplug must not keep the HUD permanently visible.
func stateChanged(a, b State) bool {
	if a.Err != b.Err || a.OutputLevel != b.OutputLevel || a.OutputMute != b.OutputMute ||
		a.RecordEnabled != b.RecordEnabled || len(a.Devices) != len(b.Devices) ||
		len(a.Apps) != len(b.Apps) {
		return true
	}
	for i := range a.Devices {
		if a.Devices[i] != b.Devices[i] {
			return true
		}
	}
	for i := range a.Apps {
		if a.Apps[i].Name != b.Apps[i].Name || a.Apps[i].Level != b.Apps[i].Level {
			return true
		}
	}
	return false
}

// Refresh reads a fresh snapshot from sndioctl.
func (p *Provider) Refresh() error {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	before := p.State()
	raw, err := run("sndioctl")
	if err != nil {
		p.setErr(err.Error())
		return err
	}
	dump, _ := run("sndioctl", "-d")
	rec, recErr := run("sysctl", "-n", "kern.audio.record")

	previousSeen := map[string]time.Time{}
	for _, app := range before.Apps {
		previousSeen[app.Name] = app.LastSeen
	}

	s := State{
		Controls:      map[string]string{},
		Updated:       time.Now(),
		RecordEnabled: recErr == nil && strings.TrimSpace(rec) == "1",
	}

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		s.Raw = append(s.Raw, line)
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		s.Controls[name] = strings.TrimSpace(value)

		switch name {
		case "output.level":
			if v, ok := parseFloat(value); ok {
				s.OutputLevel = v
			}
		case "output.mute":
			s.OutputMute = parseBool(value)
		case "input.level":
			if v, ok := parseFloat(value); ok {
				s.InputLevel = v
			}
		case "input.mute":
			s.InputMute = parseBool(value)
		}

		if m := appControlRE.FindStringSubmatch(name); m != nil {
			v, ok := parseFloat(value)
			if !ok {
				continue
			}
			seen := previousSeen[m[1]]
			if seen.IsZero() {
				seen = s.Updated
			}
			s.Apps = append(s.Apps, App{Name: m[1], Level: v, LastSeen: seen})
		}
	}

	s.Devices = parseServerDevices(dump)
	if len(s.Devices) == 0 {
		// sndiod was not started with multiple -f devices yet. The nodes still
		// give us a useful list, but switching needs tools/setup-sndiod.sh.
		dmesg, _ := run("dmesg")
		paths, _ := filepath.Glob("/dev/audio[0-9]*")
		s.Devices = physicalDevices("", dmesg, paths)
	}
	selected := leading(s.Controls["server.device"])
	for i := range s.Devices {
		s.Devices[i].Selected = s.Devices[i].Name == selected
	}

	sort.Slice(s.Apps, func(i, j int) bool {
		if s.Apps[i].Level == s.Apps[j].Level {
			return s.Apps[i].Name < s.Apps[j].Name
		}
		return s.Apps[i].Level > s.Apps[j].Level
	})

	changed := stateChanged(before, s)
	p.mu.Lock()
	p.state = s
	hook := p.onChange
	p.mu.Unlock()

	if changed && hook != nil {
		hook()
	}
	return nil
}

func (p *Provider) setErr(msg string) {
	p.mu.Lock()
	p.state.Err = msg
	p.state.Updated = time.Now()
	p.mu.Unlock()
}

// Watch starts sndioctl -m and refreshes the snapshot on changes.
func (p *Provider) Watch() {
	// sndioctl -m reports control changes, not hotplug. Poll slowly so new or
	// removed devices show up without restarting the daemon.
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-ticker.C:
				_ = p.Refresh()
			}
		}
	}()

	go func() {
		for {
			select {
			case <-p.stop:
				return
			default:
			}

			cmd := exec.Command("sndioctl", "-m")
			cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
			cmd.Stderr = io.Discard
			pipe, err := cmd.StdoutPipe()
			if err != nil {
				time.Sleep(2 * time.Second)
				continue
			}
			if err := cmd.Start(); err != nil {
				time.Sleep(2 * time.Second)
				continue
			}

			lines := make(chan struct{}, 64)
			scanner := bufio.NewScanner(pipe)
			go func() {
				for scanner.Scan() {
					select {
					case lines <- struct{}{}:
					default:
					}
				}
				close(lines)
			}()

			timer := time.NewTimer(time.Hour)
			if !timer.Stop() {
				<-timer.C
			}

		loop:
			for {
				select {
				case <-p.stop:
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					timer.Stop()
					return
				case _, ok := <-lines:
					if !ok {
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						_ = cmd.Wait()
						_ = p.Refresh()
						break loop
					}
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(150 * time.Millisecond)
				case <-timer.C:
					_ = p.Refresh()
				}
			}

			select {
			case <-p.stop:
				return
			case <-time.After(time.Second):
			}
		}
	}()
}

// validControl reports whether name was discovered from sndioctl.
func (p *Provider) validControl(name string) bool {
	if !safeControlRE.MatchString(name) {
		return false
	}
	_, ok := p.State().Controls[name]
	return ok
}

// Apply performs a semantic menu action.
func (p *Provider) Apply(action string) error {
	if action == "" || action == "none" || action == "act:none" {
		return nil
	}

	parts := strings.Split(action, ":")
	if len(parts) < 2 {
		return fmt.Errorf("invalid action %q", action)
	}

	var control, value string
	switch parts[0] {
	case "act":
		parts = parts[1:]
		if len(parts) == 0 {
			return fmt.Errorf("invalid action %q", action)
		}
		return p.Apply(strings.Join(parts, ":"))
	case "device":
		if len(parts) != 2 {
			return fmt.Errorf("invalid device action %q", action)
		}
		return p.SetPhysicalDevice(parts[1])
	case "vol":
		if len(parts) != 2 {
			return fmt.Errorf("invalid volume action %q", action)
		}
		control, value = "output.level", parts[1]
	case "volset":
		if len(parts) != 2 {
			return fmt.Errorf("invalid volume action %q", action)
		}
		control, value = "output.level", parts[1]
	case "mute":
		control, value = "output.mute", "!"
	case "input":
		if len(parts) != 2 {
			return fmt.Errorf("invalid input action %q", action)
		}
		control, value = "input.level", parts[1]
	case "inputmute":
		control, value = "input.mute", "!"
	case "app":
		if len(parts) != 3 {
			return fmt.Errorf("invalid app action %q", action)
		}
		control = "app/" + parts[1] + ".level"
		value = parts[2]
	default:
		return fmt.Errorf("unknown action %q", action)
	}

	return p.Set(control, value)
}

// Set applies a raw sndioctl control change after validating the control name
// against the last discovered snapshot.
func (p *Provider) Set(control, value string) error {
	if !p.validControl(control) {
		return fmt.Errorf("no such control %q", control)
	}
	if !safeValueRE.MatchString(value) {
		return fmt.Errorf("invalid value %q", value)
	}

	if _, err := run("sndioctl", "-q", control+"="+value); err != nil {
		return err
	}
	return p.Refresh()
}
