// Package audio translates sndio controls into a small state model.
//
// It deliberately shells out to sndioctl and ps instead of linking libsndio:
// the supported operations are all exposed by those tools, and using processes
// keeps the Go side cgo-free and easy to cross-compile.
package audio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MasterTarget is the VolumeTarget name for sndiod's output.level control.
const MasterTarget = "Master"

// ctlNameMax mirrors sndiod's CTL_NAMEMAX. sndiod keeps at most
// ctlNameMax-1 useful characters in app/NAME.level.
const ctlNameMax = 12

// maxRestoreTries bounds automatic preferred-device reassertion. A device that
// keeps drifting must not turn into an endless sndioctl loop.
const maxRestoreTries = 3

// Device is one output exposed by sndiod's server.device selector.
type Device struct {
	Name     string `json:"name"`
	Display  string `json:"display"`
	Selected bool   `json:"selected"`
}

// App is one live per-application playback control. sndiod keeps app controls
// after a client exits, so only controls backed by a running process are
// included in State.Apps.
type App struct {
	Name  string  `json:"name"`
	Level float64 `json:"level"`
}

// State is the snapshot consumed by the menu and the HUD.
type State struct {
	Devices         []Device          `json:"devices"`
	OutputLevel     float64           `json:"output_level"`
	OutputMute      bool              `json:"output_mute"`
	Apps            []App             `json:"apps"`
	VolumeTarget    string            `json:"volume_target"`
	PreferredDevice string            `json:"preferred_device,omitempty"`
	Controls        map[string]string `json:"controls"`
	Err             string            `json:"error,omitempty"`
	Updated         time.Time         `json:"updated"`
}

// Provider owns the current audio state and the sndioctl monitor process.
type Provider struct {
	mu          sync.RWMutex
	refreshMu   sync.Mutex
	writeMu     sync.Mutex
	state       State
	onChange    func()
	stop        chan struct{}
	closeOnce   sync.Once
	dmesg       string
	dmesgAt     time.Time
	desired     string
	restore     int
	lastRestore time.Time
}

var (
	appControlRE  = regexp.MustCompile(`^app/([A-Za-z0-9]+)\.level$`)
	safeValueRE   = regexp.MustCompile(`^[A-Za-z0-9_.:+\-!]+$`)
	safeControlRE = regexp.MustCompile(`^[A-Za-z0-9_./\[\]-]+$`)
	safeDeviceRE  = regexp.MustCompile(`^[0-9]+$`)
	audioAtRE     = regexp.MustCompile(`^(audio[0-9]+) at ([A-Za-z0-9]+)`)
	deviceAtRE    = regexp.MustCompile(`^([A-Za-z0-9]+) at .*"([^"]+)"`)
	detachRE      = regexp.MustCompile(`^([A-Za-z0-9]+):? detached`)
)

// excludedApps are sndio plumbing controls, not user applications.
var excludedApps = map[string]bool{
	"obhold":   true,
	"sndiod":   true,
	"sndioctl": true,
}

// New returns a provider with an empty state.
func New() *Provider {
	return &Provider{
		stop: make(chan struct{}),
		state: State{
			Controls:     map[string]string{},
			VolumeTarget: MasterTarget,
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

// Close stops background work.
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
		msg := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if msg != "" {
			return string(out), fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return string(out), fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// missingControl reports whether a write failed because the control was not
// present in the short-lived sndiod snapshot. Only those failures are safe to
// retry: retrying an add would apply the delta twice.
func missingControl(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such control") ||
		strings.Contains(msg, "invalid parameter") ||
		strings.Contains(msg, "can't open control device")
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

// appName mirrors sndiod's opt_mkapp(): keep letters only, lower-case them,
// and truncate to the sndio control-name limit.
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

// processNames turns `ps -axo comm=` output into the sanitized names sndiod
// would use for app controls. The kernel's p_comm is the executable basename,
// which is what libsndio passes to sndiod as the program name.
func processNames(out string) map[string]bool {
	names := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name := appName(line)
		if excludedApps[name] {
			continue
		}
		names[name] = true
	}
	return names
}

func liveAppNames() map[string]bool {
	out, err := run("ps", "-axo", "comm=")
	if err != nil {
		return map[string]bool{}
	}
	return processNames(out)
}

// parseServerDevices reads sndioctl -d lines such as
// "server.device=2(ThinkPad Dock U)". The number is sndiod's selector index,
// which matches the order of the -f rsnd/N flags, so it is also the value
// passed back to sndioctl when switching. Entries without a display may still
// be useful when dmesg knows the hardware, so they are kept here and filtered
// by mergeDevices.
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
		if j := strings.LastIndex(rest, "("); j >= 0 && strings.HasSuffix(rest, ")") {
			display = rest[j+1 : len(rest)-1]
		}
		devices = append(devices, Device{Name: name, Display: display})
	}
	return devices
}

// dmesgInfo records the last attach/detach state seen in dmesg. sndiod only
// opens a configured device when it is needed, so a device that was unplugged
// and plugged back in can still have an empty server.device display. dmesg is
// the independent signal that the hardware is present again.
type dmesgInfo struct {
	attachLine   map[string]int
	detachLine   map[string]int
	parent       map[string]string
	parentAttach map[string]int
	parentDetach map[string]int
	desc         map[string]string
}

func newDmesgInfo() dmesgInfo {
	return dmesgInfo{
		attachLine:   map[string]int{},
		detachLine:   map[string]int{},
		parent:       map[string]string{},
		parentAttach: map[string]int{},
		parentDetach: map[string]int{},
		desc:         map[string]string{},
	}
}

func parseDmesg(out string) dmesgInfo {
	d := newDmesgInfo()
	for i, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := deviceAtRE.FindStringSubmatch(line); m != nil {
			d.desc[m[1]] = m[2]
			d.parentAttach[m[1]] = i
		}
		if m := audioAtRE.FindStringSubmatch(line); m != nil {
			d.attachLine[m[1]] = i
			d.parent[m[1]] = m[2]
		}
		if m := detachRE.FindStringSubmatch(line); m != nil {
			name := m[1]
			if strings.HasPrefix(name, "audio") {
				d.detachLine[name] = i
			} else {
				d.parentDetach[name] = i
			}
		}
	}
	return d
}

// attached reports whether dmesg knows this audio index and whether its last
// state is attached.
func (d dmesgInfo) attached(name string) (known, present bool) {
	at, ok := d.attachLine["audio"+name]
	if !ok {
		return false, false
	}
	if det, ok := d.detachLine["audio"+name]; ok && det > at {
		return true, false
	}
	if parent := d.parent["audio"+name]; parent != "" {
		if det, ok := d.parentDetach[parent]; ok && det > at {
			return true, false
		}
	}
	return true, true
}

func (d dmesgInfo) deviceName(name string) string {
	parent := d.parent["audio"+name]
	if parent == "" {
		parent = "audio" + name
	}
	if desc := d.desc[parent]; desc != "" {
		return desc
	}
	if parent != "audio"+name {
		return parent
	}
	return "audio" + name
}

// mergeDevices keeps only devices that are actually present. sndiod supplies
// the exact name it reports; dmesg fills the gap for hardware that sndiod has
// not opened yet and removes nodes that were unplugged.
func mergeDevices(parsed []Device, dmesg dmesgInfo, dmesgOK bool) []Device {
	devices := make([]Device, 0, len(parsed))
	for _, d := range parsed {
		known, present := dmesg.attached(d.Name)
		if dmesgOK && known && !present {
			continue
		}
		if d.Display == "" {
			if !dmesgOK || !known || !present {
				continue
			}
			d.Display = dmesg.deviceName(d.Name)
		}
		if d.Display == "" {
			continue
		}
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool { return numericLess(devices[i].Name, devices[j].Name) })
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

// shouldRestoreDevice reports whether sndiod drifted away from the output the
// user last chose through obdesk.
func shouldRestoreDevice(devices []Device, preferred string) bool {
	if preferred == "" {
		return false
	}
	present := false
	selected := false
	for _, d := range devices {
		if d.Name != preferred {
			continue
		}
		present = true
		selected = d.Selected
		break
	}
	return present && !selected
}

func (p *Provider) preferredDevice() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.desired
}

func (p *Provider) setPreferredDevice(name string) {
	p.mu.Lock()
	p.desired = name
	p.restore = 0
	p.mu.Unlock()
}

func (p *Provider) resetRestore() {
	p.mu.Lock()
	p.restore = 0
	p.mu.Unlock()
}

// claimRestore increments the attempt counter when another automatic reassert
// is allowed.
func (p *Provider) claimRestore() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.restore >= maxRestoreTries {
		return false
	}
	p.restore++
	return true
}

// logRestore reports an automatic correction at most once every 30 seconds.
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

// dmesgText returns dmesg, re-reading it at most every five seconds so hotplug
// changes are noticed without running dmesg on every control refresh.
func (p *Provider) dmesgText() (string, bool) {
	p.mu.RLock()
	text, at := p.dmesg, p.dmesgAt
	p.mu.RUnlock()
	if !at.IsZero() && time.Since(at) < 5*time.Second {
		return text, text != ""
	}
	out, err := run("dmesg")
	p.mu.Lock()
	if err != nil {
		p.dmesg, p.dmesgAt = "", time.Now()
	} else {
		p.dmesg, p.dmesgAt = out, time.Now()
	}
	p.mu.Unlock()
	return out, err == nil
}

// stateChanged reports whether a refresh produced anything the HUD cares
// about. Polling for hotplug must not keep the HUD permanently visible.
func stateChanged(a, b State) bool {
	if a.Err != b.Err || a.OutputLevel != b.OutputLevel || a.OutputMute != b.OutputMute ||
		a.VolumeTarget != b.VolumeTarget ||
		len(a.Devices) != len(b.Devices) || len(a.Apps) != len(b.Apps) {
		return true
	}
	for i := range a.Devices {
		if a.Devices[i] != b.Devices[i] {
			return true
		}
	}
	for i := range a.Apps {
		if a.Apps[i] != b.Apps[i] {
			return true
		}
	}
	return false
}

// Refresh reads a fresh snapshot from sndioctl and the process table.
func (p *Provider) Refresh() error {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	before := p.State()
	raw, err := run("sndioctl", "-f", "snd/default")
	if err != nil {
		p.setErr(err.Error())
		return err
	}
	dump, _ := run("sndioctl", "-d", "-f", "snd/default")
	dmesgText, dmesgOK := p.dmesgText()
	active := liveAppNames()

	s := State{
		Controls:     map[string]string{},
		Updated:      time.Now(),
		Devices:      []Device{},
		Apps:         []App{},
		VolumeTarget: before.VolumeTarget,
	}

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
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
		}

		if m := appControlRE.FindStringSubmatch(name); m != nil {
			app := m[1]
			if excludedApps[app] || !active[app] {
				continue
			}
			v, ok := parseFloat(value)
			if !ok {
				continue
			}
			s.Apps = append(s.Apps, App{Name: app, Level: v})
		}
	}

	s.Devices = mergeDevices(parseServerDevices(dump), parseDmesg(dmesgText), dmesgOK)
	selected := leading(s.Controls["server.device"])
	for i := range s.Devices {
		s.Devices[i].Selected = s.Devices[i].Name == selected
	}

	preferred := p.preferredDevice()
	if preferred == "" {
		if selected != "" {
			preferred = selected
			p.setPreferredDevice(preferred)
		}
	} else if shouldRestoreDevice(s.Devices, preferred) {
		if p.claimRestore() {
			p.writeMu.Lock()
			_, err := run("sndioctl", "-q", "-f", "snd/default", "server.device="+preferred)
			p.writeMu.Unlock()
			if err == nil {
				for i := range s.Devices {
					s.Devices[i].Selected = s.Devices[i].Name == preferred
				}
				p.logRestore(preferred)
			}
		}
	} else {
		p.resetRestore()
	}
	s.PreferredDevice = preferred

	sort.Slice(s.Apps, func(i, j int) bool { return s.Apps[i].Name < s.Apps[j].Name })

	if s.VolumeTarget == "" {
		s.VolumeTarget = MasterTarget
	}
	if s.VolumeTarget != MasterTarget {
		stillLive := false
		for _, app := range s.Apps {
			if app.Name == s.VolumeTarget {
				stillLive = true
				break
			}
		}
		if !stillLive {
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
	old := p.state.Err
	p.state.Err = msg
	p.state.Updated = time.Now()
	hook := p.onChange
	p.mu.Unlock()
	if old != msg && hook != nil {
		hook()
	}
}

// Watch starts the sndioctl monitor and a slow hotplug poll.
func (p *Provider) Watch() {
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

			cmd := exec.Command("sndioctl", "-f", "snd/default", "-m")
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

// SetPhysicalDevice switches sndiod's current device without restarting it, so
// running programs keep their connection and volume keys follow the new output.
func (p *Provider) SetPhysicalDevice(name string) error {
	if !safeDeviceRE.MatchString(name) {
		return fmt.Errorf("invalid device %q", name)
	}
	found := false
	for _, d := range p.State().Devices {
		if d.Name == name {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unknown device %q", name)
	}

	p.writeMu.Lock()
	_, err := run("sndioctl", "-q", "-f", "snd/default", "server.device="+name)
	p.writeMu.Unlock()
	if err != nil {
		return err
	}
	p.setPreferredDevice(name)
	return p.Refresh()
}

// CycleDevice selects the next or previous device and wraps around.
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
// of the applications that are currently playing.
func (p *Provider) SetVolumeTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		target = MasterTarget
	}
	if target != MasterTarget {
		found := false
		for _, app := range p.State().Apps {
			if app.Name == target {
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
	hook := p.onChange
	p.mu.Unlock()

	if changed && hook != nil {
		hook()
	}
	return nil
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
	case "master":
		// The Master section always changes the output control, even when
		// the volume keys are currently following an application target.
		if len(parts) != 2 {
			return fmt.Errorf("invalid master action %q", action)
		}
		control, value = "output.level", parts[1]
	case "mute":
		control, value = "output.mute", "!"
	case "app":
		if len(parts) != 3 {
			return fmt.Errorf("invalid app action %q", action)
		}
		// A one-off adjustment must work without changing the target.
		control = "app/" + parts[1] + ".level"
		value = parts[2]
	default:
		return fmt.Errorf("unknown action %q", action)
	}

	return p.Set(control, value)
}

// Set applies a raw sndioctl control change after validating the control name
// against the last discovered snapshot. Writes are serialized, and a missing
// control is retried once after a refresh; an add is never applied twice.
func (p *Provider) Set(control, value string) error {
	if !safeControlRE.MatchString(control) {
		return fmt.Errorf("invalid control %q", control)
	}
	if !safeValueRE.MatchString(value) {
		return fmt.Errorf("invalid value %q", value)
	}

	// The snapshot can be one monitor tick behind: an app may have just
	// created its control, or sndiod may have rebuilt the set after a device
	// change. Refresh once before rejecting a control.
	if !p.validControl(control) {
		_ = p.Refresh()
		if !p.validControl(control) {
			return fmt.Errorf("no such control %q", control)
		}
	}

	p.writeMu.Lock()
	_, err := run("sndioctl", "-q", "-f", "snd/default", control+"="+value)
	p.writeMu.Unlock()
	if err != nil && missingControl(err) {
		_ = p.Refresh()
		if p.validControl(control) {
			p.writeMu.Lock()
			_, err = run("sndioctl", "-q", "-f", "snd/default", control+"="+value)
			p.writeMu.Unlock()
		}
	}
	if err != nil {
		return err
	}
	return p.Refresh()
}
