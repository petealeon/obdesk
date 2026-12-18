// obdeskd is the per-session obdesk daemon.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"obdesk/internal/audio"
	"obdesk/internal/display"
	"obdesk/internal/ipc"
	"obdesk/internal/launch"
	"obdesk/internal/ui"
)

type hudMode int

const (
	hudOff hudMode = iota
	hudTransient
	hudPersistent
	hudNotice
)

const (
	transientMS = 2000
	noticeFlash = 2 * time.Second
	obholdRetry = 2 * time.Second
)

// HUD owns the obhud process. Its mode decides why it is visible:
//
//   - transient: a volume or device adjustment, hides after two seconds;
//   - persistent: the user toggled it on, stays until toggled off;
//   - notice: started only for a launch indicator, closes when notices clear.
//
// A persistent HUD and a volume flash keep their existing mode when a launch
// notice appears. Toggling the HUD off while a notice is pending suppresses
// the notice line until the notice clears.
type HUD struct {
	mu         sync.Mutex
	mode       hudMode
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	suppressed bool
	lastAdjust time.Time
	hideAt     time.Time
	hideTimer  *time.Timer
	state      func() audio.State
	notices    func() []launch.Notice
}

// NewHUD returns a HUD whose frames come from state. The caller wires notices
// after constructing the launch watcher.
func NewHUD(state func() audio.State) *HUD {
	return &HUD{state: state}
}

func findHelper(name, env string) (string, error) {
	var candidates []string
	if v := os.Getenv(env); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "libexec", "obdesk", name),
			filepath.Join(home, "obdesk", name),
		)
	}
	candidates = append(candidates, "./"+name, "./hud/"+name)

	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s not found (set %s)", name, env)
}

func (h *HUD) writeLocked() error {
	if h.stdin == nil {
		return fmt.Errorf("hud not running")
	}
	extra := ""
	if !h.suppressed && h.notices != nil {
		extra = launch.Format(h.notices(), time.Now())
	}
	_, err := io.WriteString(h.stdin, ui.HUD(h.state(), extra))
	return err
}

// startLocked starts obhud. Transient instances hide two seconds after the
// last frame; persistent and notice instances stay up until stopped.
func (h *HUD) startLocked(mode hudMode) error {
	path, err := findHelper("obhud", "OBDESK_HUD")
	if err != nil {
		return err
	}
	args := []string{}
	if mode == hudTransient {
		args = append(args, "-t", fmt.Sprint(transientMS))
	}
	cmd := exec.Command(path, args...)
	cmd.Env = os.Environ()
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return err
	}

	h.mode = mode
	h.cmd = cmd
	h.stdin = stdin
	if err := h.writeLocked(); err != nil {
		h.stopLocked()
		return err
	}
	return nil
}

func (h *HUD) noticesLocked() []launch.Notice {
	if h.notices == nil {
		return nil
	}
	return h.notices()
}

func (h *HUD) scheduleHideLocked(at time.Time) {
	if h.hideTimer != nil {
		h.hideTimer.Stop()
	}
	h.hideAt = at
	wait := time.Until(at)
	if wait < 0 {
		wait = 0
	}
	h.hideTimer = time.AfterFunc(wait, h.RefreshNotices)
}

// refreshLocked reconciles the HUD mode with the current notices and timers.
func (h *HUD) refreshLocked() {
	notices := h.noticesLocked()
	if h.suppressed {
		if len(notices) == 0 {
			h.suppressed = false
		} else {
			return
		}
	}
	ready := launch.AnyReady(notices, time.Now())

	switch h.mode {
	case hudOff:
		if ready {
			if err := h.startLocked(hudNotice); err != nil {
				log.Printf("obdeskd: start hud for launch: %v", err)
			}
		}
	case hudTransient:
		visible := time.Since(h.lastAdjust) < transientMS*time.Millisecond
		if visible {
			if err := h.writeLocked(); err != nil {
				h.stopLocked()
			}
			return
		}
		if ready {
			h.stopLocked()
			if err := h.startLocked(hudNotice); err != nil {
				log.Printf("obdeskd: start hud for launch: %v", err)
			}
		}
	case hudPersistent:
		if err := h.writeLocked(); err != nil {
			h.stopLocked()
		}
	case hudNotice:
		if len(notices) > 0 {
			if err := h.writeLocked(); err != nil {
				h.stopLocked()
			}
			return
		}
		if h.hideAt.After(time.Now()) {
			if err := h.writeLocked(); err != nil {
				h.stopLocked()
			}
			return
		}
		h.stopLocked()
	}
}

// Toggle switches between a persistent HUD and no HUD. A transient instance is
// promoted. A notice-only instance is dismissed like any other visible HUD;
// toggling off while a launch is pending suppresses the notice until it clears.
func (h *HUD) Toggle() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	switch h.mode {
	case hudOff:
		h.suppressed = false
		return h.startLocked(hudPersistent)
	case hudPersistent:
		notices := h.noticesLocked()
		h.stopLocked()
		if len(notices) > 0 {
			h.suppressed = true
		}
		return nil
	case hudNotice:
		notices := h.noticesLocked()
		h.stopLocked()
		if len(notices) > 0 {
			h.suppressed = true
		}
		return nil
	default: // hudTransient
		h.stopLocked()
		h.suppressed = false
		return h.startLocked(hudPersistent)
	}
}

// Flash shows the HUD for a volume or device adjustment.
func (h *HUD) Flash() {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := time.Now()
	h.lastAdjust = now
	switch h.mode {
	case hudOff:
		if err := h.startLocked(hudTransient); err != nil {
			log.Printf("obdeskd: start hud: %v", err)
			return
		}
		// At the end of a normal flash, give a pending launch notice a
		// chance to take over instead of disappearing with the timer.
		h.scheduleHideLocked(now.Add(transientMS * time.Millisecond))
	case hudTransient:
		h.scheduleHideLocked(now.Add(transientMS * time.Millisecond))
		if err := h.writeLocked(); err != nil {
			h.stopLocked()
		}
	case hudPersistent:
		if err := h.writeLocked(); err != nil {
			h.stopLocked()
		}
	case hudNotice:
		h.scheduleHideLocked(now.Add(noticeFlash))
		if err := h.writeLocked(); err != nil {
			h.stopLocked()
		}
	}
}

// Update refreshes a persistent or notice HUD. A transient HUD is left alone:
// writing a frame to a hidden obhud would map it again, so background polling
// would look like a fresh adjustment. Flash handles transient writes.
func (h *HUD) Update() {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch h.mode {
	case hudPersistent, hudNotice:
		if err := h.writeLocked(); err != nil {
			h.stopLocked()
		}
	}
}

// RefreshNotices is called when a launch notice appears, clears, or finishes
// its debounce.
func (h *HUD) RefreshNotices() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refreshLocked()
}

func (h *HUD) stopLocked() {
	if h.hideTimer != nil {
		h.hideTimer.Stop()
		h.hideTimer = nil
	}
	h.hideAt = time.Time{}
	if h.stdin != nil {
		_ = h.stdin.Close()
		h.stdin = nil
	}
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
		_ = h.cmd.Wait()
	}
	h.cmd = nil
	h.mode = hudOff
}

func (h *HUD) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopLocked()
}

// obhold keeps sndiod's control set alive for the session. The helper
// reconnects itself when sndiod restarts; this supervisor only restarts the
// process if it exits.
type obholdProc struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	stop chan struct{}
	once sync.Once
}

func startObhold() *obholdProc {
	path, err := findHelper("obhold", "OBDESK_HOLD")
	if err != nil {
		log.Printf("obdeskd: obhold: %v", err)
		return nil
	}
	h := &obholdProc{stop: make(chan struct{})}
	go h.run(path)
	return h
}

func (h *obholdProc) run(path string) {
	for {
		select {
		case <-h.stop:
			return
		default:
		}
		args := []string{}
		if os.Getenv("OBDESK_HOLD_PLAYBACK") != "" {
			// Diagnostic fallback: hold the device with an inaudible
			// playback stream instead of a control connection.
			args = append(args, "-p")
		}
		cmd := exec.Command(path, args...)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			log.Printf("obdeskd: start obhold: %v", err)
		} else {
			h.mu.Lock()
			h.cmd = cmd
			h.mu.Unlock()
			_ = cmd.Wait()
			h.mu.Lock()
			if h.cmd == cmd {
				h.cmd = nil
			}
			h.mu.Unlock()
		}
		select {
		case <-h.stop:
			return
		case <-time.After(obholdRetry):
		}
	}
}

func (h *obholdProc) Stop() {
	if h == nil {
		return
	}
	h.once.Do(func() { close(h.stop) })
	h.mu.Lock()
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
	h.mu.Unlock()
}

func menuArgs(pos string) []string {
	args := []string{"-i"}
	if pos != "" {
		args = append(args, "-p", pos)
	}
	return args
}

func menuBinary() (string, error) {
	if path, err := findHelper("obmenu", "OBDESK_MENU"); err == nil {
		return path, nil
	}
	// Keep the old xmenu fallback for checkouts that have not rebuilt the
	// helper yet. Digit keys only select immediately in obmenu.
	if path, err := exec.LookPath("xmenu"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("obmenu not found (run make; set OBDESK_MENU to override)")
}

func runMenu(title, spec string) (string, error) {
	path, err := menuBinary()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(path, menuArgs(os.Getenv("OBDESK_MENU_POS"))...)
	// Both obmenu and xmenu use argv[0] for the window title; xmenu 4.6.1
	// rejects a positional title even though its usage line advertises one.
	cmd.Args[0] = title
	cmd.Stdin = strings.NewReader(spec)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		// A menu closes with exit 1 and no output when Escape is pressed.
		// Treat that as a normal cancellation instead of logging an error
		// for every dismissed menu.
		if len(bytes.TrimSpace(out)) == 0 && msg == "" {
			return "", nil
		}
		name := filepath.Base(path)
		if msg != "" {
			return "", fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func writeResponse(conn net.Conn, resp ipc.Response) {
	_ = json.NewEncoder(conn).Encode(resp)
}

// shouldFlashHUD limits auto-show to adjustments the user made, not background
// polling or plain state queries.
func shouldFlashHUD(cmd string, args []string, action string) bool {
	switch cmd {
	case "volume", "device":
		return true
	case "set":
		if len(args) > 0 {
			return args[0] == "output.level" || args[0] == "output.mute" ||
				strings.HasPrefix(args[0], "app/")
		}
	case "menu":
		if len(args) > 0 && args[0] == "display" {
			return false
		}
		return strings.HasPrefix(action, "act:vol") ||
			strings.HasPrefix(action, "act:master:") ||
			strings.HasPrefix(action, "act:app:") ||
			strings.HasPrefix(action, "act:device:") ||
			strings.HasPrefix(action, "act:target:") ||
			action == "act:mute"
	}
	return false
}

func handle(conn net.Conn, p *audio.Provider, disp *display.Provider, hud *HUD, menuMu *sync.Mutex, notices func() []launch.Notice) {
	defer conn.Close()

	var req ipc.Request
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		writeResponse(conn, ipc.Response{Error: err.Error()})
		return
	}

	resp := ipc.Response{OK: true}
	switch req.Cmd {
	case "ping":
		// nothing to do
	case "state":
		data, err := json.Marshal(p.State())
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
		} else {
			resp.Data = data
		}
	case "notices":
		data, err := json.Marshal(notices())
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
		} else {
			resp.Data = data
		}
	case "menu":
		which := "audio"
		if len(req.Args) > 0 {
			which = req.Args[0]
		}
		var (
			action string
			err    error
		)
		menuMu.Lock()
		switch which {
		case "display":
			_ = disp.Refresh()
			action, err = runMenu("Display", ui.DisplayMenu(disp.State()))
		case "audio":
			action, err = runMenu("Audio", ui.Menu(p.State()))
		default:
			err = fmt.Errorf("unknown menu %q", which)
		}
		menuMu.Unlock()
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		resp.Action = action
		if which == "display" {
			if err := disp.Apply(action); err != nil {
				resp = ipc.Response{Error: err.Error()}
			}
			break
		}
		if err := p.Apply(action); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "display-state":
		_ = disp.Refresh()
		data, err := json.Marshal(disp.State())
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
		} else {
			resp.Data = data
		}
	case "display-restore":
		if err := disp.Refresh(); err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		s := disp.State()
		if s.Internal == "" {
			resp = ipc.Response{Error: "no internal display detected"}
			break
		}
		resp.Action = "act:pos:" + s.Internal + ":on"
		if err := disp.SetPosition(s.Internal, display.PosOn); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "display-position":
		if len(req.Args) != 2 {
			resp = ipc.Response{Error: "usage: display-position OUTPUT POSITION"}
			break
		}
		if err := disp.Refresh(); err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		resp.Action = "act:pos:" + req.Args[0] + ":" + req.Args[1]
		if err := disp.SetPosition(req.Args[0], req.Args[1]); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "display-resolution":
		if len(req.Args) != 2 && len(req.Args) != 3 {
			resp = ipc.Response{Error: "usage: display-resolution OUTPUT WxH [RATE]"}
			break
		}
		if err := disp.Refresh(); err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		w, h, err := display.ParseSize(req.Args[1])
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		rate := 0.0
		if len(req.Args) == 3 {
			rate, err = strconv.ParseFloat(req.Args[2], 64)
			if err != nil {
				resp = ipc.Response{Error: "invalid rate " + req.Args[2]}
				break
			}
		}
		resp.Action = fmt.Sprintf("act:mode:%s:%dx%d:%s", req.Args[0], w, h, display.RateArg(rate))
		if err := disp.SetMode(req.Args[0], w, h, rate); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "set":
		if len(req.Args) != 2 {
			resp = ipc.Response{Error: "usage: set CONTROL VALUE"}
			break
		}
		if err := p.Set(req.Args[0], req.Args[1]); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "volume":
		if len(req.Args) != 1 {
			resp = ipc.Response{Error: "usage: volume up|down|mute"}
			break
		}
		var action string
		switch req.Args[0] {
		case "up":
			action = "act:vol:+0.05"
		case "down":
			action = "act:vol:-0.05"
		case "mute":
			action = "act:mute"
		default:
			resp = ipc.Response{Error: "unknown volume action " + req.Args[0]}
			break
		}
		if resp.OK {
			resp.Action = action
			if err := p.Apply(action); err != nil {
				resp = ipc.Response{Error: err.Error()}
			}
		}
	case "device":
		if len(req.Args) != 1 {
			resp = ipc.Response{Error: "usage: device INDEX|next|prev"}
			break
		}
		var err error
		switch req.Args[0] {
		case "next":
			resp.Action = "act:device:next"
			err = p.CycleDevice(1)
		case "prev":
			resp.Action = "act:device:prev"
			err = p.CycleDevice(-1)
		default:
			resp.Action = "act:device:" + req.Args[0]
			err = p.SetPhysicalDevice(req.Args[0])
		}
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	case "hud":
		if err := hud.Toggle(); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	default:
		resp = ipc.Response{Error: "unknown command " + req.Cmd}
	}

	if resp.OK && shouldFlashHUD(req.Cmd, req.Args, resp.Action) {
		hud.Flash()
	}

	writeResponse(conn, resp)
}

func serve(p *audio.Provider, disp *display.Provider, hud *HUD, notices func() []launch.Notice) error {
	path, err := ipc.SocketPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		conn, dialErr := net.Dial("unix", path)
		if dialErr == nil {
			conn.Close()
			return fmt.Errorf("obdeskd already running")
		}
		_ = os.Remove(path)
	}

	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ln.Close()
	_ = os.Chmod(path, 0600)

	var menuMu sync.Mutex
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go handle(conn, p, disp, hud, &menuMu, notices)
	}
}

func main() {
	log.SetFlags(0)

	// obdeskd allocates little but wakes every two seconds. A lower GC target
	// keeps the resident heap closer to the live state size without adding
	// noticeable CPU work.
	debug.SetGCPercent(25)

	p := audio.New()
	if err := p.Refresh(); err != nil {
		log.Printf("obdeskd: initial refresh: %v", err)
	}

	disp := display.New()
	if err := disp.Refresh(); err != nil {
		log.Printf("obdeskd: initial display refresh: %v", err)
	}

	hud := NewHUD(p.State)

	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("obdeskd: home directory: %v", err)
	}
	watcher := launch.New(filepath.Join(home, ".obdesk", "apps"))
	watcher.SetChangeHook(hud.RefreshNotices)
	hud.notices = watcher.Notices
	watcher.Start()

	hold := startObhold()
	p.SetChangeHook(hud.Update)
	p.Watch()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		watcher.Close()
		hud.Stop()
		hold.Stop()
		p.Close()
		if path, err := ipc.SocketPath(); err == nil {
			_ = os.Remove(path)
		}
		os.Exit(0)
	}()

	defer watcher.Close()
	defer hud.Stop()
	defer hold.Stop()
	defer p.Close()

	if err := serve(p, disp, hud, watcher.Notices); err != nil {
		log.Fatalf("obdeskd: %v", err)
	}
}
