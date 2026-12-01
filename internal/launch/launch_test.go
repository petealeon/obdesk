package launch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps")
	content := `# comment
firefox
thunderbird=Mail
  gimp-2.10 = GIMP 2.10
=
`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := loadEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Comm: "firefox", Label: "Firefox"},
		{Comm: "thunderbird", Label: "Mail"},
		{Comm: "gimp-2.10", Label: "GIMP 2.10"},
	}
	if len(got) != len(want) {
		t.Fatalf("loadEntries() = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("loadEntries()[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestMergeEntriesOverridesDefaults(t *testing.T) {
	base := []Entry{{Comm: "firefox", Label: "Firefox"}}
	extra := []Entry{
		{Comm: "Firefox", Label: "Browser"},
		{Comm: "custom", Label: "Custom"},
	}
	got := mergeEntries(base, extra)
	if len(got) != 2 {
		t.Fatalf("mergeEntries() = %#v, want 2 entries", got)
	}
	if got[0].Label != "Browser" {
		t.Fatalf("default label not overridden: %#v", got[0])
	}
	if got[1].Comm != "custom" {
		t.Fatalf("new entry missing: %#v", got[1])
	}
}

func TestMatchesIsPrefixAndCaseInsensitive(t *testing.T) {
	for _, tc := range []struct {
		comm  string
		entry string
		want  bool
	}{
		{"firefox", "firefox", true},
		{"Firefox", "firefox", true},
		{"gimp-2.10", "gimp", true},
		{"gimp", "gimp-2.10", false},
		{"chromium", "chrome", false},
	} {
		if got := matches(tc.comm, tc.entry); got != tc.want {
			t.Fatalf("matches(%q, %q) = %v, want %v", tc.comm, tc.entry, got, tc.want)
		}
	}
}

func TestDetectBaselineThenLaunch(t *testing.T) {
	w := New("")
	w.entries = []Entry{{Comm: "firefox", Label: "Firefox"}}

	started, _ := w.detect([]proc{{PID: 10, PPID: 1, Comm: "firefox"}})
	if len(started) != 0 {
		t.Fatalf("baseline produced notices: %#v", started)
	}

	started, _ = w.detect(nil)
	if len(started) != 0 {
		t.Fatalf("app exit produced notices: %#v", started)
	}

	started, first := w.detect([]proc{{PID: 11, PPID: 1, Comm: "firefox"}})
	if len(started) != 1 || started[0].Comm != "firefox" {
		t.Fatalf("launch not detected: %#v", started)
	}
	if first["firefox"].PID != 11 {
		t.Fatalf("first PID = %d, want 11", first["firefox"].PID)
	}

	started, _ = w.detect([]proc{
		{PID: 11, PPID: 1, Comm: "firefox"},
		{PID: 12, PPID: 11, Comm: "firefox"},
	})
	if len(started) != 0 {
		t.Fatalf("helper process produced a second notice: %#v", started)
	}

	w.detect(nil)
	started, _ = w.detect([]proc{{PID: 13, PPID: 1, Comm: "firefox"}})
	if len(started) != 1 {
		t.Fatalf("relaunch after exit not detected: %#v", started)
	}
}

func TestDetectCommChange(t *testing.T) {
	w := New("")
	w.entries = []Entry{{Comm: "firefox", Label: "Firefox"}}

	w.detect([]proc{{PID: 20, PPID: 1, Comm: "sh"}})
	started, _ := w.detect([]proc{{PID: 20, PPID: 1, Comm: "firefox"}})
	if len(started) != 1 || started[0].Comm != "firefox" {
		t.Fatalf("comm change from sh to firefox not detected: %#v", started)
	}
}

func TestDetectPrefix(t *testing.T) {
	w := New("")
	w.entries = []Entry{{Comm: "gimp", Label: "GIMP"}}

	w.detect(nil)
	started, first := w.detect([]proc{{PID: 30, PPID: 1, Comm: "gimp-2.10"}})
	if len(started) != 1 || started[0].Comm != "gimp" {
		t.Fatalf("prefix match not detected: %#v", started)
	}
	if first["gimp"].Comm != "gimp-2.10" {
		t.Fatalf("first comm = %q, want gimp-2.10", first["gimp"].Comm)
	}
}

func TestFormat(t *testing.T) {
	now := time.Now()
	future := []Notice{{Label: "Firefox", ReadyAt: now.Add(time.Second)}}
	if got := Format(future, now); got != "" {
		t.Fatalf("Format(future) = %q, want empty", got)
	}
	if AnyReady(future, now) {
		t.Fatal("AnyReady(future) = true, want false")
	}

	ready := []Notice{
		{Label: "Firefox", ReadyAt: now.Add(-time.Second)},
		{Label: "Thunderbird", ReadyAt: now.Add(-time.Second)},
		{Label: "Firefox", ReadyAt: now.Add(-time.Second)},
	}
	if !AnyReady(ready, now) {
		t.Fatal("AnyReady(ready) = false, want true")
	}
	want := "Opening Firefox, Thunderbird"
	if got := Format(ready, now); got != want {
		t.Fatalf("Format(ready) = %q, want %q", got, want)
	}
}

func TestLabel(t *testing.T) {
	for in, want := range map[string]string{
		"firefox":    "Firefox",
		"sofficebin": "LibreOffice",
		"chromium":   "Chromium",
		"unknown":    "Unknown",
	} {
		if got := Label(in); got != want {
			t.Fatalf("Label(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewLoadsExtraEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps")
	if err := os.WriteFile(path, []byte("custom=My App\n"), 0644); err != nil {
		t.Fatal(err)
	}
	w := New(path)
	found := false
	for _, e := range w.Entries() {
		if e.Comm == "custom" && e.Label == "My App" {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom entry missing from %#v", w.Entries())
	}
}
