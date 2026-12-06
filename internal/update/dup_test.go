package update

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplain(t *testing.T) {
	for code, want := range map[int]struct{ ok, reboot bool }{
		0: {true, false}, 102: {true, true}, 103: {true, false}, 107: {true, false},
		7: {false, false}, 4: {false, false}, 8: {false, false}, 1: {false, false},
	} {
		r := explain(code)
		if r.OK != want.ok || r.Reboot != want.reboot || (code != 0 && r.Note == "") {
			t.Errorf("exit %d: %+v", code, r)
		}
	}
}

func TestCounter(t *testing.T) {
	if n, total, ok := counter("(12/1179) Installing: vim-9.1-1.1.x86_64"); !ok || n != 12 || total != 1179 {
		t.Fatalf("got %d/%d %v", n, total, ok)
	}
	if _, _, ok := counter("Loading repository data..."); ok {
		t.Fatal("found a counter in a step without one")
	}
}

// The update's log is read while zypper still writes it, to the very end.
func TestTailFollowsAGrowingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	w, _ := os.Create(path)
	r, _ := os.Open(path)
	done := make(chan struct{})
	got := make(chan string)
	go func() {
		b, _ := io.ReadAll(&tail{r, done})
		got <- string(b)
	}()
	w.WriteString("<stream>")
	time.Sleep(300 * time.Millisecond)
	w.WriteString("</stream>")
	w.Close()
	close(done)
	if s := <-got; s != "<stream></stream>" {
		t.Fatalf("got %q", s)
	}
}

// What the person sees while it runs: zypper's real progress, as XML.
func TestWatchUpdateProgress(t *testing.T) {
	events := make(chan Event, 8)
	go func() {
		watch(strings.NewReader(`<?xml version='1.0'?><stream><progress id="1" name="(1/3) Installing: a-1-1.1.x86_64" value="0"/><message type="info">Done</message></stream>`), events)
		close(events)
	}()
	var steps []string
	for ev := range events {
		steps = append(steps, ev.Step)
	}
	if len(steps) != 2 || steps[0] != "(1/3) Installing: a-1-1.1.x86_64" {
		t.Fatalf("steps %q", steps)
	}
}

// From the dev laptop's first real update through kalango
func TestClosingNotes(t *testing.T) {
	log := `<stream>
<message type="info">Error from %transfiletriggerpostun(systemd-262.2-2.1.x86_64)</message>
<message type="info">Error from %transfiletriggerin(systemd-262.2-2.1.x86_64)</message>
<message type="info">There are running programs which still use files and libraries deleted or updated by recent upgrades. They should be restarted to benefit from the latest updates. Run 'zypper ps -s' to list these programs.</message>
<message type="info">Reboot is suggested to ensure that your system benefits from these updates.</message>
</stream>`
	notes, reboot := closingNotes([]byte(log))
	if !reboot || len(notes) != 2 || !strings.Contains(notes[0], "(systemd)") || !strings.Contains(notes[1], "still use files") {
		t.Fatalf("notes %q, reboot %v", notes, reboot)
	}
}

func TestExplainInstall(t *testing.T) {
	if r := explainInstall(4); r.OK || !strings.Contains(r.Note, "changed nothing") {
		t.Fatalf("%+v", r)
	}
	if r := explainInstall(0); !r.OK {
		t.Fatalf("%+v", r)
	}
}

// Live: zypper's real search, no root needed. Skipped where zypper isn't.
func TestSearchAndOffersLive(t *testing.T) {
	if _, err := exec.LookPath("zypper"); err != nil {
		t.Skip()
	}
	found, err := Search(context.Background(), "kron")
	if err != nil || len(found) == 0 {
		t.Fatalf("found %+v, %v", found, err)
	}
	var hit bool
	for _, f := range found {
		hit = hit || (f.Name == "krohnkite" && f.Summary != "")
	}
	if !hit {
		t.Fatalf("kron didn't find krohnkite: %+v", found)
	}
	offers, err := Offers(context.Background(), "krohnkite")
	if err != nil || len(offers) == 0 || offers[0].Version == "" || offers[0].Repo == "" {
		t.Fatalf("offers %+v, %v", offers, err)
	}
	if none, err := Search(context.Background(), "no-such-package-kalango-xyz"); err != nil || len(none) != 0 {
		t.Fatalf("nothing should match: %+v, %v", none, err)
	}
}

func TestMatch(t *testing.T) {
	all := []Found{
		{Name: "krohnkite", Summary: "A dynamic tiling extension for KWin 6"},
		{Name: "kronosnet", Summary: "Network abstraction layer"},
		{Name: "kio-extras", Summary: "Additional KIO slaves for KDE"},
		{Name: "polonium", Summary: "Auto-tiling for KWin"},
		{Name: "krita", Summary: "Digital painting"},
		{Name: "krohnkite", Summary: "A dynamic tiling extension for KWin 6"}, // a second repository
	}
	names := func(f []Found) (n []string) {
		for _, x := range f {
			n = append(n, x.Name)
		}
		return
	}
	for term, want := range map[string][]string{
		"kron":        {"kronosnet", "krohnkite"}, // starts with, then in order
		"krohn":       {"krohnkite"},
		"tiling":      {"polonium", "krohnkite"}, // summaries, shorter name first
		"tiling kwin": {"polonium", "krohnkite"},
		"KRITA":       {"krita"},
		"zzz":         nil,
	} {
		if got := names(Match(all, term, 10)); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: got %v, want %v", term, got, want)
		}
	}
}

// Live: when zypper last refreshed, readable without root.
func TestReposRefreshedLive(t *testing.T) {
	if _, err := os.Stat(rawCache); err != nil {
		t.Skip()
	}
	when, err := ReposRefreshed(context.Background())
	if err != nil || when.IsZero() || when.After(time.Now()) {
		t.Fatalf("%v, %v", when, err)
	}
}

// zypper's question, when it can't install something, is the explanation
func TestProblemsFromAPrompt(t *testing.T) {
	p, err := parse([]byte(`<?xml version='1.0'?>
<stream>
<message type="info">Resolving package dependencies...</message>
<prompt id="1">
<description>Problem: 1: Detailed information: 
- nothing provides &apos;cascadia-fonts&apos; needed by the to be installed kalango-settings-1.0-1.1.noarch
 Solution 1: do not install kalango-settings-1.0-1.1.noarch
</description>
<text>Choose from above solutions by number or cancel</text>
</prompt>
</stream>`))
	if err != nil || len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "nothing provides 'cascadia-fonts'") {
		t.Fatalf("problems %q, %v", p.Problems, err)
	}
}
