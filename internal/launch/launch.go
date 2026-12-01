// Package launch watches the process table for applications starting and
// reports a short "Opening X" notice until their window appears.
//
// It deliberately does not wrap launchers. cwm runs commands directly and the
// daemon cannot see which menu entry was chosen, so the process table is the
// only common signal. A new process whose comm matches a watch entry starts a
// notice; a tiny X helper clears it when a matching window is mapped.
package launch

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Entry is one watch-list row. Comm is matched as a prefix against the
// kernel's process name, so "gimp" also matches "gimp-2.10".
type Entry struct {
	Comm  string
	Label string
}

// Notice is one pending "Opening X" line.
type Notice struct {
	Label   string
	PID     int
	ReadyAt time.Time
}

type notice struct {
	Notice
	id   int
	comm string
}

// Watcher polls the process table and owns the active notices.
type Watcher struct {
	mu       sync.Mutex
	entries  []Entry
	baseline bool
	running  map[string]bool
	notices  map[int]*notice
	nextID   int
	onChange func()
	stop     chan struct{}
	closeOne sync.Once
	cfgPath  string
	debounce time.Duration
	waitwin  string
	timeout  time.Duration
}

// Defaults are the common desktop applications shipped with the daemon. The
// labels are nicer than a plain capitalization of the process name.
var Defaults = []Entry{
	{Comm: "firefox", Label: "Firefox"},
	{Comm: "thunderbird", Label: "Thunderbird"},
	{Comm: "chrome", Label: "Chrome"},
	{Comm: "chromium", Label: "Chromium"},
	{Comm: "soffice", Label: "LibreOffice"},
	{Comm: "gimp", Label: "GIMP"},
	{Comm: "inkscape", Label: "Inkscape"},
	{Comm: "mpv", Label: "mpv"},
	{Comm: "vlc", Label: "VLC"},
}

// New returns a watcher that reads extra entries from cfgPath.
func New(cfgPath string) *Watcher {
	w := &Watcher{
		running:  map[string]bool{},
		notices:  map[int]*notice{},
		stop:     make(chan struct{}),
		cfgPath:  cfgPath,
		debounce: 400 * time.Millisecond,
		timeout:  120 * time.Second,
	}
	w.entries = append([]Entry(nil), Defaults...)
	if cfgPath != "" {
		if extra, err := loadEntries(cfgPath); err == nil {
			w.entries = mergeEntries(w.entries, extra)
		} else if !os.IsNotExist(err) {
			log.Printf("obdeskd: launch list: %v", err)
		}
	}
	return w
}

// SetChangeHook registers a callback invoked when notices appear or clear.
func (w *Watcher) SetChangeHook(fn func()) {
	w.mu.Lock()
	w.onChange = fn
	w.mu.Unlock()
}

// SetWaitwin overrides the obwaitwin path. Tests do not start processes.
func (w *Watcher) SetWaitwin(path string) {
	w.mu.Lock()
	w.waitwin = path
	w.mu.Unlock()
}

// Notices returns a copy of the currently active notices.
func (w *Watcher) Notices() []Notice {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Notice, 0, len(w.notices))
	for _, n := range w.notices {
		out = append(out, n.Notice)
	}
	// Map iteration is random. Sort so the HUD line does not reorder itself
	// between frames when two applications start together.
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReadyAt.Equal(out[j].ReadyAt) {
			return out[i].Label < out[j].Label
		}
		return out[i].ReadyAt.Before(out[j].ReadyAt)
	})
	return out
}

// Entries returns the active watch list, mostly for diagnostics.
func (w *Watcher) Entries() []Entry {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Entry(nil), w.entries...)
}

// Close stops polling and clears pending notices.
func (w *Watcher) Close() {
	w.closeOne.Do(func() { close(w.stop) })
}

// Start runs the process poller until Close.
func (w *Watcher) Start() {
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		w.poll()
		for {
			select {
			case <-w.stop:
				return
			case <-ticker.C:
				w.poll()
			}
		}
	}()
}

type proc struct {
	PID  int
	PPID int
	Comm string
}

func listProcs() ([]proc, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	var procs []proc
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		procs = append(procs, proc{PID: pid, PPID: ppid, Comm: fields[2]})
	}
	return procs, nil
}

func matches(comm, entry string) bool {
	return strings.HasPrefix(strings.ToLower(comm), strings.ToLower(entry))
}

// detect updates the running set from one process snapshot and returns the
// entries that went from absent to present. The caller holds w.mu. The first
// matching process is returned alongside each started entry.
func (w *Watcher) detect(procs []proc) ([]Entry, map[string]proc) {
	nowRunning := map[string]bool{}
	first := map[string]proc{}
	for _, e := range w.entries {
		for _, p := range procs {
			if matches(p.Comm, e.Comm) {
				nowRunning[e.Comm] = true
				if _, ok := first[e.Comm]; !ok {
					first[e.Comm] = p
				}
				break
			}
		}
	}

	if !w.baseline {
		w.running = nowRunning
		w.baseline = true
		return nil, first
	}

	var started []Entry
	for _, e := range w.entries {
		if nowRunning[e.Comm] && !w.running[e.Comm] {
			started = append(started, e)
		}
	}
	w.running = nowRunning
	return started, first
}

func (w *Watcher) poll() {
	procs, err := listProcs()
	if err != nil {
		log.Printf("obdeskd: launch poll: %v", err)
		return
	}

	w.mu.Lock()
	started, first := w.detect(procs)

	var added []*notice
	now := time.Now()
	for _, e := range started {
		p, ok := first[e.Comm]
		if !ok {
			continue
		}
		n := &notice{
			Notice: Notice{
				Label:   e.Label,
				PID:     p.PID,
				ReadyAt: now.Add(w.debounce),
			},
			id:   w.nextID,
			comm: p.Comm,
		}
		w.nextID++
		w.notices[n.id] = n
		added = append(added, n)
	}
	hook := w.onChange
	w.mu.Unlock()

	for _, n := range added {
		go w.wait(n)
	}
	if len(added) > 0 {
		time.AfterFunc(w.debounce, w.notify)
		if hook != nil {
			hook()
		}
	}
}

func (w *Watcher) notify() {
	w.mu.Lock()
	hook := w.onChange
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (w *Watcher) waitwinPath() string {
	w.mu.Lock()
	path := w.waitwin
	w.mu.Unlock()
	if path != "" {
		return path
	}
	return findWaitwin()
}

func findWaitwin() string {
	var candidates []string
	if v := os.Getenv("OBDESK_WAITWIN"); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "obwaitwin"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "libexec", "obdesk", "obwaitwin"),
			filepath.Join(home, "obdesk", "obwaitwin"),
		)
	}
	candidates = append(candidates, "./obwaitwin", "./hud/obwaitwin")
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func (w *Watcher) wait(n *notice) {
	path := w.waitwinPath()
	if path == "" {
		log.Printf("obdeskd: obwaitwin not found; clearing launch notice for %s", n.Label)
		time.Sleep(2 * time.Second)
		w.clear(n.id)
		return
	}

	cmd := exec.Command(path,
		"-pid", strconv.Itoa(n.PID),
		"-class", n.comm,
		"-timeout", strconv.Itoa(int(w.timeout/time.Second)))
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil && errors.Is(err, exec.ErrNotFound) {
		log.Printf("obdeskd: run obwaitwin: %v", err)
		time.Sleep(2 * time.Second)
	}
	w.clear(n.id)
}

func (w *Watcher) clear(id int) {
	w.mu.Lock()
	delete(w.notices, id)
	hook := w.onChange
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func loadEntries(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var entries []Entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		comm, label, ok := strings.Cut(line, "=")
		comm = strings.TrimSpace(comm)
		if comm == "" {
			continue
		}
		if !ok || strings.TrimSpace(label) == "" {
			label = titleCase(comm)
		} else {
			label = strings.TrimSpace(label)
		}
		entries = append(entries, Entry{Comm: comm, Label: label})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func mergeEntries(base, extra []Entry) []Entry {
	out := append([]Entry(nil), base...)
	for _, e := range extra {
		replaced := false
		for i := range out {
			if strings.EqualFold(out[i].Comm, e.Comm) {
				out[i] = e
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, e)
		}
	}
	return out
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

// Label returns the display name for a process or sndiod control name. It is
// shared by the launch notices and the audio overlay so both spell "Firefox"
// and "LibreOffice" the same way.
func Label(comm string) string {
	lc := strings.ToLower(comm)
	switch {
	case strings.HasPrefix(lc, "soffice"):
		return "LibreOffice"
	case strings.HasPrefix(lc, "chromium"):
		return "Chromium"
	}
	for _, e := range Defaults {
		if strings.EqualFold(e.Comm, comm) {
			return e.Label
		}
	}
	return titleCase(comm)
}

// Format returns the second HUD line for the current notices, or "".
func Format(notices []Notice, now time.Time) string {
	var labels []string
	seen := map[string]bool{}
	for _, n := range notices {
		if now.Before(n.ReadyAt) {
			continue
		}
		if seen[n.Label] {
			continue
		}
		seen[n.Label] = true
		labels = append(labels, n.Label)
	}
	if len(labels) == 0 {
		return ""
	}
	return "Opening " + strings.Join(labels, ", ")
}

// AnyReady reports whether at least one notice has passed its debounce.
func AnyReady(notices []Notice, now time.Time) bool {
	for _, n := range notices {
		if !now.Before(n.ReadyAt) {
			return true
		}
	}
	return false
}

// String is useful in logs and tests.
func (e Entry) String() string {
	if e.Label == e.Comm {
		return e.Comm
	}
	return fmt.Sprintf("%s=%s", e.Comm, e.Label)
}
