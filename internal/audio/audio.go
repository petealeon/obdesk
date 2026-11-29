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
	state     State
	onChange  func()
	stop      chan struct{}
	closeOnce sync.Once
}

var (
	appControlRE   = regexp.MustCompile(`^app/([A-Za-z0-9]+)\.level$`)
	safeValueRE    = regexp.MustCompile(`^[A-Za-z0-9_.:+\-!]+$`)
	safeControlRE  = regexp.MustCompile(`^[A-Za-z0-9_./\[\]-]+$`)
	rsndRE         = regexp.MustCompile(`rsnd/([0-9]+)`)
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

func sndiodDevice(flags string) string {
	if m := rsndRE.FindStringSubmatch(flags); m != nil {
		return m[1]
	}
	return ""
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

// switchSteps returns the commands needed to select a physical device.
// OBDESK_SWITCH_AUDIO can point at a non-interactive script; otherwise obdesk
// calls rcctl directly through doas -n so a missing rule fails instead of
// hanging on a password prompt.
func switchSteps(n string) ([][]string, error) {
	if !deviceNumberRE.MatchString(n) {
		return nil, fmt.Errorf("invalid device number %q", n)
	}
	if path := os.Getenv("OBDESK_SWITCH_AUDIO"); path != "" {
		return [][]string{{path, n}}, nil
	}
	return [][]string{
		{"doas", "-n", "/usr/sbin/rcctl", "set", "sndiod", "flags", "-f rsnd/" + n},
		{"doas", "-n", "/usr/sbin/rcctl", "restart", "sndiod"},
	}, nil
}

// SetPhysicalDevice restarts sndiod on /dev/audioN and refreshes the snapshot.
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

	steps, err := switchSteps(name)
	if err != nil {
		return err
	}
	for _, args := range steps {
		if _, err := run(args...); err != nil {
			return err
		}
	}

	// sndiod may need a moment after rcctl restart before sndioctl answers.
	for i := 0; i < 10; i++ {
		err = p.Refresh()
		if err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

// Refresh reads a fresh snapshot from sndioctl.
func (p *Provider) Refresh() error {
	raw, err := run("sndioctl")
	if err != nil {
		p.setErr(err.Error())
		return err
	}
	flags, _ := run("rcctl", "get", "sndiod", "flags")
	dmesg, _ := run("dmesg")
	rec, recErr := run("sysctl", "-n", "kern.audio.record")

	previousSeen := map[string]time.Time{}
	for _, app := range p.State().Apps {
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

	paths, _ := filepath.Glob("/dev/audio[0-9]*")
	s.Devices = physicalDevices(sndiodDevice(flags), dmesg, paths)

	sort.Slice(s.Apps, func(i, j int) bool {
		if s.Apps[i].Level == s.Apps[j].Level {
			return s.Apps[i].Name < s.Apps[j].Name
		}
		return s.Apps[i].Level > s.Apps[j].Level
	})

	p.mu.Lock()
	p.state = s
	hook := p.onChange
	p.mu.Unlock()

	if hook != nil {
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
