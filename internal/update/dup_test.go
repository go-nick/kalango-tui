package update

import (
	"io"
	"os"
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
