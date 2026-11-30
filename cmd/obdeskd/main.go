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
	"strings"
	"sync"
	"syscall"

	"obdesk/internal/audio"
	"obdesk/internal/ipc"
	"obdesk/internal/ui"
)

type HUD struct {
	mu        sync.Mutex
	enabled   bool
	transient bool
	cmd       *exec.Cmd
	stdin     io.WriteCloser
}

func envWithDefaults() []string {
	env := os.Environ()
	defaults := []string{
		"OBDESK_FONT=IBMPlexMono:pixelsize=16:antialias=true",
		"OBDESK_FG=#f4f4f4",
		"OBDESK_BG=#161616",
	}
	for _, kv := range defaults {
		key := strings.SplitN(kv, "=", 2)[0]
		if os.Getenv(key) == "" {
			env = append(env, kv)
		}
	}
	return env
}

func findHUD() (string, error) {
	var candidates []string
	if v := os.Getenv("OBDESK_HUD"); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "obhud"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, "obdesk", "obhud"),
			filepath.Join(home, ".local", "libexec", "obdesk", "obhud"),
		)
	}
	candidates = append(candidates, "./hud/obhud")

	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("obhud not found (set OBDESK_HUD)")
}

func (h *HUD) write(s audio.State) error {
	if h.stdin == nil {
		return fmt.Errorf("hud not running")
	}
	_, err := io.WriteString(h.stdin, ui.HUD(s))
	return err
}

// startLocked starts obhud. Transient instances hide two seconds after the
// last frame; persistent instances stay up until toggled off.
func (h *HUD) startLocked(p *audio.Provider, transient bool) error {
	path, err := findHUD()
	if err != nil {
		return err
	}
	args := []string{}
	if transient {
		args = append(args, "-t", "2000")
	}
	cmd := exec.Command(path, args...)
	cmd.Env = envWithDefaults()
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return err
	}

	h.enabled = true
	h.transient = transient
	h.cmd = cmd
	h.stdin = stdin
	if err := h.write(p.State()); err != nil {
		h.stopLocked()
		return err
	}
	return nil
}

// Toggle switches between a persistent HUD and no HUD. A transient volume
// flash is promoted to a persistent HUD rather than ignored.
func (h *HUD) Toggle(p *audio.Provider) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.enabled {
		return h.startLocked(p, false)
	}
	if !h.transient {
		h.stopLocked()
		return nil
	}
	h.stopLocked()
	return h.startLocked(p, false)
}

// Flash shows the HUD for two seconds after a volume or device adjustment,
// starting it if needed and resetting the timer if it is already visible.
func (h *HUD) Flash(p *audio.Provider) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.enabled {
		if err := h.startLocked(p, true); err != nil {
			log.Printf("obdeskd: start hud: %v", err)
		}
		return
	}
	if err := h.write(p.State()); err != nil {
		h.stopLocked()
	}
}

// Update refreshes a persistent HUD. A transient HUD is left alone: writing a
// frame to a hidden obhud would map it again, so background polling or an app
// stopping would look like a fresh volume adjustment. Flash handles writes for
// transient instances.
func (h *HUD) Update(s audio.State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.enabled || h.transient {
		return
	}
	if err := h.write(s); err != nil {
		h.stopLocked()
	}
}

func (h *HUD) stopLocked() {
	if h.stdin != nil {
		_ = h.stdin.Close()
		h.stdin = nil
	}
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
		_ = h.cmd.Wait()
	}
	h.cmd = nil
	h.enabled = false
	h.transient = false
}

func (h *HUD) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopLocked()
}

func menuArgs(pos string) []string {
	args := []string{"-i"}
	if pos != "" {
		args = append(args, "-p", pos)
	}
	return args
}

func runMenu(spec string) (string, error) {
	cmd := exec.Command("xmenu", menuArgs(os.Getenv("OBDESK_MENU_POS"))...)
	// xmenu 4.6.1 uses argv[0] for the window title and rejects a positional
	// title even though its usage line advertises one.
	cmd.Args[0] = "Audio"
	cmd.Stdin = strings.NewReader(spec)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("xmenu: %w: %s", err, msg)
		}
		return "", fmt.Errorf("xmenu: %w", err)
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
			return args[0] == "output.level" || strings.HasPrefix(args[0], "app/")
		}
	case "menu":
		return strings.HasPrefix(action, "act:vol") ||
			strings.HasPrefix(action, "act:app:") ||
			strings.HasPrefix(action, "act:device:") ||
			action == "act:mute"
	}
	return false
}

func handle(conn net.Conn, p *audio.Provider, hud *HUD, menuMu *sync.Mutex) {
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
	case "menu":
		menuMu.Lock()
		action, err := runMenu(ui.Menu(p.State()))
		menuMu.Unlock()
		if err != nil {
			resp = ipc.Response{Error: err.Error()}
			break
		}
		resp.Action = action
		if err := p.Apply(action); err != nil {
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
		if err := hud.Toggle(p); err != nil {
			resp = ipc.Response{Error: err.Error()}
		}
	default:
		resp = ipc.Response{Error: "unknown command " + req.Cmd}
	}

	if resp.OK && shouldFlashHUD(req.Cmd, req.Args, resp.Action) {
		hud.Flash(p)
	}

	writeResponse(conn, resp)
}

func serve(p *audio.Provider, hud *HUD) error {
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
		go handle(conn, p, hud, &menuMu)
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

	hud := &HUD{}
	p.SetChangeHook(func() { hud.Update(p.State()) })
	p.Watch()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		hud.Stop()
		p.Close()
		if path, err := ipc.SocketPath(); err == nil {
			_ = os.Remove(path)
		}
		os.Exit(0)
	}()

	defer hud.Stop()
	defer p.Close()

	if err := serve(p, hud); err != nil {
		log.Fatalf("obdeskd: %v", err)
	}
}
