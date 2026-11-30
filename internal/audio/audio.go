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
	"log"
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

// MasterTarget is the VolumeTarget name for sndiod's output.level control.
const MasterTarget = "Master"

// Device is one physical audio device exposed as /dev/audioN.
type Device struct {
	Name     string `json:"name"`
	Display  string `json:"display"`
	Selected bool   `json:"selected"`
	Physical bool   `json:"physical"`
}

// App is one per-application playback volume exposed by sndiod. sndiod keeps
// app controls after a client exits, so Active distinguishes a live sndio
// stream from a stale control name.
type App struct {
	Name     string    `json:"name"`
	Level    float64   `json:"level"`
	Active   bool      `json:"active"`
	LastSeen time.Time `json:"last_seen"`
}

// State is the snapshot consumed by the menu and the HUD.
type State struct {
	Devices         []Device          `json:"devices"`
	OutputLevel     float64           `json:"output_level"`
	OutputMute      bool              `json:"output_mute"`
	InputLevel      float64           `json:"input_level"`
	InputMute       bool              `json:"input_mute"`
	Apps            []App             `json:"apps"`
	RecordEnabled   bool              `json:"record_enabled"`
	VolumeTarget    string            `json:"volume_target"`
	PreferredDevice string            `json:"preferred_device,omitempty"`
	Controls        map[string]string `json:"controls"`
	Raw             []string          `json:"raw"`
	Err             string            `json:"error,omitempty"`
	Updated         time.Time         `json:"updated"`
}

// Provider owns the current audio state and the sndioctl monitor process.
type Provider struct {
	mu            sync.RWMutex
	refreshMu     sync.Mutex
	state         State
	onChange      func()
	stop          chan struct{}
	closeOnce     sync.Once
	dmesg         string
	dmesgLoaded   bool
	desiredDevice string
	lastRestore   time.Time
}

const ctlNameMax = 16

var (
	appControlRE   = regexp.MustCompile(`^app/([A-Za-z0-9]+)\.level$`)
	safeValueRE    = regexp.MustCompile(`^[A-Za-z0-9_.:+\-!]+$`)
	safeControlRE  = regexp.MustCompile(`^[A-Za-z0-9_./\[\]-]+$`)
	audioAtRE      = regexp.MustCompile(`^audio([0-9]+) at ([A-Za-z0-9]+)`)
	deviceDescRE   = regexp.MustCompile(`^([A-Za-z0-9]+) at .*"([^"]+)"`)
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

// shouldRestoreDevice reports whether sndiod drifted away from the output the
// user last chose through obdesk. sndiod can migrate the default sub-device
// back to its first working device after a hotplug or reopen event, even when
// the preferred device is still present.
func shouldRestoreDevice(s State, preferred string) bool {
	if preferred == "" {
		return false
	}
	present := false
	selected := false
	for _, d := range s.Devices {
		if d.Name != preferred {
			continue
		}
		present = true
		selected = d.Selected
		break
	}
	return present && !selected
}

// appName mirrors sndiod's opt_mkapp(): keep letters only, lower-case them,
// and truncate to the sndio control-name limit. That makes a process command
// name comparable to an app/NAME.level control.
func appName(who string) string {
	var b strings.Builder
	for _, r := range who {
		switch {
		case r >= 'A' && r <= 'Z':
			r += 'a' - 'A'
		case r >= 'a' && r <= 'z':
		default:
			continue
		}
		if b.Len() == ctlNameMax-1 {
			break
		}
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return "noname"
	}
	return b.String()
}

// sndioSockets lists the Unix sockets sndiod uses for audio streams. sndiod
// itself and sndioctl hold server/control sockets there too; those are filtered
// out by command name below.
func sndioSockets() []string {
	var paths []string
	for _, pattern := range []string{"/tmp/sndio/sock*", "/tmp/sndio-*/sock*"} {
		matches, _ := filepath.Glob(pattern)
		paths = append(paths, matches...)
	}
	return paths
}

// appNamesFromFstat turns fstat rows into the sanitized names sndiod uses for
// app controls. fstat columns are USER CMD PID FD ..., so CMD and PID are
// fields 1 and 2. Header and socket-only rows are ignored by the PID check.
func appNamesFromFstat(out string) map[string]bool {
	active := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[2])
		if err != nil || pid <= 0 {
			continue
		}
		name := appName(fields[1])
		if name == "" || name == "sndiod" || name == "sndioctl" {
			continue
		}
		active[name] = true
	}
	return active
}

// activeAppNames reports which sndiod app controls belong to a process that
// currently has an audio stream open. sndiod keeps app controls after clients
// exit, so sndioctl alone cannot tell a live stream from a stale control.
//
// No process-name fallback is used: a running Firefox with stopped audio is
// not an active stream. If fstat cannot read the sockets, the honest answer is
// that no active app can be identified.
func activeAppNames() map[string]bool {
	paths := sndioSockets()
	if len(paths) == 0 {
		return map[string]bool{}
	}
	fstatArgs := append([]string{"fstat"}, paths...)
	out, err := run(fstatArgs...)
	if err != nil {
		return map[string]bool{}
	}
	return appNamesFromFstat(out)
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
			Display:  display,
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

// physicalDevices lists attached /dev/audioN devices. When dmesg is readable
// it is used to drop stale device nodes and to use the reported labels.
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
		if m := deviceDescRE.FindStringSubmatch(line); m != nil {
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
		display := descriptions[parent]
		if display == "" {
			display = parent
		}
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

	previous := p.preferredDevice()
	p.setPreferredDevice(name)
	if _, err := run("sndioctl", "-q", "server.device="+name); err != nil {
		p.setPreferredDevice(previous)
		return err
	}
	return p.Refresh()
}

// CycleDevice selects the next or previous physical device. It wraps around so
// a single cwm binding can move through every output.
func (p *Provider) CycleDevice(delta int) error {
	s := p.State()
	if len(s.Devices) == 0 {
		return fmt.Errorf("no output devices discovered")
	}
	index := -1
	for i, d := range s.Devices {
		if d.Selected {
			index = i
			break
		}
	}
	if index < 0 {
		index = 0
	}
	next := (index + delta) % len(s.Devices)
	if next < 0 {
		next += len(s.Devices)
	}
	return p.SetPhysicalDevice(s.Devices[next].Name)
}

// SetVolumeTarget chooses what the volume keys control: MasterTarget or one
// of the application controls currently reported by sndiod.
func (p *Provider) SetVolumeTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		target = MasterTarget
	}
	if target != MasterTarget {
		found := false
		for _, app := range p.State().Apps {
			if app.Name == target && app.Active {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown or inactive volume target %q", target)
		}
	}

	p.mu.Lock()
	changed := p.state.VolumeTarget != target
	p.state.VolumeTarget = target
	p.mu.Unlock()

	if changed {
		p.notify()
	}
	return nil
}

// preferredDevice returns the output last chosen through obdesk.
func (p *Provider) preferredDevice() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.desiredDevice
}

// setPreferredDevice records an explicit obdesk device choice.
func (p *Provider) setPreferredDevice(name string) {
	p.mu.Lock()
	p.desiredDevice = name
	p.mu.Unlock()
}

// logRestore reports an automatic correction at most once every 30 seconds so
// a persistently failing device does not fill the daemon log.
func (p *Provider) logRestore(name string) {
	now := time.Now()
	p.mu.Lock()
	due := now.Sub(p.lastRestore) >= 30*time.Second
	if due {
		p.lastRestore = now
	}
	p.mu.Unlock()
	if due {
		log.Printf("obdeskd: restored preferred output device %s", name)
	}
}

// notify runs the change hook with a fresh snapshot.
func (p *Provider) notify() {
	p.mu.RLock()
	hook := p.onChange
	p.mu.RUnlock()
	if hook != nil {
		hook()
	}
}

// stateChanged reports whether a refresh produced anything the HUD cares
// about. Polling for hotplug must not keep the HUD permanently visible.
func stateChanged(a, b State) bool {
	if a.Err != b.Err || a.OutputLevel != b.OutputLevel || a.OutputMute != b.OutputMute ||
		a.VolumeTarget != b.VolumeTarget || a.RecordEnabled != b.RecordEnabled ||
		len(a.Devices) != len(b.Devices) || len(a.Apps) != len(b.Apps) {
		return true
	}
	for i := range a.Devices {
		if a.Devices[i] != b.Devices[i] {
			return true
		}
	}
	for i := range a.Apps {
		if a.Apps[i].Name != b.Apps[i].Name || a.Apps[i].Level != b.Apps[i].Level ||
			a.Apps[i].Active != b.Apps[i].Active {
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
	activeApps := activeAppNames()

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
			s.Apps = append(s.Apps, App{
				Name:     m[1],
				Level:    v,
				Active:   activeApps[m[1]],
				LastSeen: seen,
			})
		}
	}

	s.Devices = parseServerDevices(dump)
	if len(s.Devices) == 0 {
		// sndiod was not started with multiple -f devices yet. The nodes still
		// give us a useful list, but switching needs tools/setup-sndiod.sh.
		// dmesg does not change during a session, so read it once only.
		p.mu.RLock()
		dmesg, loaded := p.dmesg, p.dmesgLoaded
		p.mu.RUnlock()
		if !loaded {
			dmesg, _ = run("dmesg")
			p.mu.Lock()
			p.dmesg, p.dmesgLoaded = dmesg, true
			p.mu.Unlock()
		}
		paths, _ := filepath.Glob("/dev/audio[0-9]*")
		s.Devices = physicalDevices("", dmesg, paths)
	}
	selected := leading(s.Controls["server.device"])
	for i := range s.Devices {
		s.Devices[i].Selected = s.Devices[i].Name == selected
	}

	preferred := p.preferredDevice()
	if preferred == "" {
		// The first snapshot establishes the baseline. Later changes are only
		// recorded when they come through SetPhysicalDevice.
		for _, d := range s.Devices {
			if d.Selected {
				preferred = d.Name
				p.setPreferredDevice(preferred)
				break
			}
		}
	}
	s.PreferredDevice = preferred
	if shouldRestoreDevice(s, preferred) {
		if _, err := run("sndioctl", "-q", "server.device="+preferred); err == nil {
			for i := range s.Devices {
				s.Devices[i].Selected = s.Devices[i].Name == preferred
			}
			p.logRestore(preferred)
		}
	}

	sort.Slice(s.Apps, func(i, j int) bool {
		if s.Apps[i].Active != s.Apps[j].Active {
			return s.Apps[i].Active
		}
		if s.Apps[i].Level == s.Apps[j].Level {
			return s.Apps[i].Name < s.Apps[j].Name
		}
		return s.Apps[i].Level > s.Apps[j].Level
	})

	s.VolumeTarget = before.VolumeTarget
	if s.VolumeTarget == "" {
		s.VolumeTarget = MasterTarget
	}
	if s.VolumeTarget != MasterTarget {
		stillActive := false
		for _, app := range s.Apps {
			if app.Name == s.VolumeTarget && app.Active {
				stillActive = true
				break
			}
		}
		if !stillActive {
			// A stopped app must not keep the volume keys pointed at a
			// stale sndiod control. Fall back to master/current output.
			s.VolumeTarget = MasterTarget
		}
	}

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
	target := p.State().VolumeTarget
	if target == "" {
		target = MasterTarget
	}
	targetControl := func() string {
		if target != MasterTarget {
			return "app/" + target + ".level"
		}
		return "output.level"
	}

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
		switch parts[1] {
		case "next":
			return p.CycleDevice(1)
		case "prev":
			return p.CycleDevice(-1)
		default:
			return p.SetPhysicalDevice(parts[1])
		}
	case "target":
		if len(parts) == 2 && parts[1] == "master" {
			return p.SetVolumeTarget(MasterTarget)
		}
		if len(parts) == 3 && parts[1] == "app" {
			return p.SetVolumeTarget(parts[2])
		}
		return fmt.Errorf("invalid target action %q", action)
	case "vol", "volset":
		if len(parts) != 2 {
			return fmt.Errorf("invalid volume action %q", action)
		}
		control, value = targetControl(), parts[1]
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
		// A one-off adjustment must work for idle controls too. Only an
		// explicit act:target:app action changes the volume-key target.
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
