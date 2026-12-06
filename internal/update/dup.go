package update

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Result is how a real update went.
type Result struct {
	Code     int      // zypper's exit code
	OK       bool     // the update is installed, possibly with a note
	Note     string   // what the exit code means, in plain words; empty when all went well
	Reboot   bool     // a restart is needed to finish
	Problems []string // zypper's own error messages
	Notes    []string // what zypper said at the end worth knowing, in plain words
	Changes  *Preview // what zypper did: installed, upgraded, removed
	Log      string   // the full output, kept on disk
	Took     time.Duration
}

// Dup installs the update the person reviewed with the dry run: zypper dup as
// root, without refreshing the repositories, so it installs what the dry run showed.
// It accepts package licenses, as an interactive zypper dup asks the person to.
//
// It's written to survive kalango: zypper runs in its own process group and writes
// to a log file, so neither closing the terminal, nor ctrl+c, nor kalango quitting
// interrupts an update halfway. snapper's zypper plugin takes the snapshots before
// and after.
func Dup(password, logDir string) (<-chan Event, string, error) {
	return runRoot(password, logDir, "dup", explain, "dup", "--auto-agree-with-licenses")
}

// runRoot runs zypper as root, safe from interruption, following its log. explain
// turns zypper's exit code into plain words for this action.
func runRoot(password, logDir, name string, explain func(int) Result, zypperArgs ...string) (<-chan Event, string, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, "", err
	}
	logPath := filepath.Join(logDir, name+"-"+time.Now().Format("2006-01-02-150405")+".xml")
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", err
	}
	var stderr bytes.Buffer
	args := []string{"-n"}
	if password != "" {
		args = []string{"-S", "-p", ""}
	}
	args = append(append(args, "zypper", "--non-interactive", "--no-refresh", "--xmlout"), zypperArgs...)
	cmd := exec.Command("sudo", args...)
	if password != "" {
		cmd.Stdin = strings.NewReader(password + "\n")
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdout, cmd.Stderr = out, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // ctrl+c and a closing terminal don't reach it
	start := time.Now()
	if err := cmd.Start(); err != nil {
		out.Close()
		return nil, "", err
	}

	events := make(chan Event, 16)
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		out.Close()
		close(exited)
	}()
	go func() {
		defer close(events)
		in, err := os.Open(logPath)
		if err != nil {
			<-exited
			events <- Event{Done: true, Err: err}
			return
		}
		defer in.Close()
		steps := make(chan Event, 16)
		go func() {
			watch(&tail{in, exited}, steps)
			close(steps)
		}()
		for ev := range steps {
			if n, total, ok := counter(ev.Step); ok {
				ev.Percent = n * 100 / total
			}
			events <- ev
		}
		<-exited
		code := 0
		if waitErr != nil {
			code = -1
			if exit, ok := waitErr.(*exec.ExitError); ok {
				code = exit.ExitCode()
			}
		}
		r := explain(code)
		r.Log, r.Took = logPath, time.Since(start)
		if data, err := os.ReadFile(logPath); err == nil {
			if p, err := parse(data); err == nil {
				r.Problems, r.Changes = p.Problems, p
			}
			notes, reboot := closingNotes(data)
			r.Notes, r.Reboot = notes, r.Reboot || reboot
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" && !r.OK {
			r.Problems = append(r.Problems, msg)
		}
		events <- Event{Done: true, Result: &r}
	}()
	return events, logPath, nil
}

// explain turns zypper's exit code into plain words.
func explain(code int) Result {
	r := Result{Code: code, OK: true}
	switch code {
	case 0:
	case 102:
		r.Reboot, r.Note = true, "Restart the computer to finish: the update changed the kernel or core system libraries."
	case 103:
		r.Note = "zypper updated itself first. Run the dry run and the update again to install the rest."
	case 106:
		r.Note = "Some repositories couldn't be read, so their packages weren't updated."
	case 107:
		r.Note = "The update is installed, but some packages' setup scripts failed. The log says which."
	case 7:
		r.OK, r.Note = false, "Another program is installing software right now (Discover, YaST or another zypper). Nothing was changed. Wait for it to finish and try again."
	case 4:
		r.OK, r.Note = false, "zypper couldn't work out the update, so nothing was installed. Run the dry run again: something changed since."
	case 8:
		r.OK, r.Note = false, "zypper stopped while installing. The snapshot from before the update is the way back if something's broken."
	default:
		r.OK, r.Note = false, fmt.Sprintf("zypper stopped with error %d. The log has the details; the snapshot from before the update is the way back if something's broken.", code)
	}
	return r
}

var counterRe = regexp.MustCompile(`\((\d+)/(\d+)\)`)

// counter finds zypper's "(12/1179)" in a step: how far through the packages it is.
func counter(step string) (n, total int, ok bool) {
	m := counterRe.FindStringSubmatch(step)
	if m == nil {
		return 0, 0, false
	}
	n, _ = strconv.Atoi(m[1])
	total, _ = strconv.Atoi(m[2])
	return n, total, total > 0
}

// tail reads a file another process is still writing, until that process exits.
type tail struct {
	f    *os.File
	done <-chan struct{}
}

func (t *tail) Read(p []byte) (int, error) {
	for {
		n, err := t.f.Read(p)
		if n > 0 {
			return n, nil
		}
		if err != nil && err != io.EOF {
			return 0, err
		}
		select {
		case <-t.done:
			if n, _ := t.f.Read(p); n > 0 {
				return n, nil
			}
			return 0, io.EOF
		case <-time.After(200 * time.Millisecond):
		}
	}
}

var scriptErrRe = regexp.MustCompile(`Error from %[a-z]+\(([^)]+)\)`)

// closingNotes reads what zypper says as information, though it matters: failed
// package scripts, programs still using replaced files, a suggested restart.
func closingNotes(data []byte) (notes []string, reboot bool) {
	var doc struct {
		Messages []struct {
			Text string `xml:",chardata"`
		} `xml:"message"`
	}
	xml.Unmarshal(data, &doc)
	var scripts []string
	seen := map[string]bool{}
	stale := false
	for _, m := range doc.Messages {
		t := m.Text
		switch {
		case strings.Contains(t, "Reboot is suggested"):
			reboot = true
		case strings.Contains(t, "still use files and libraries deleted or updated"):
			stale = true
		default:
			if s := scriptErrRe.FindStringSubmatch(t); s != nil {
				name := pkgName(s[1])
				if !seen[name] {
					seen[name] = true
					scripts = append(scripts, name)
				}
			}
		}
	}
	if len(scripts) > 0 {
		notes = append(notes, fmt.Sprintf("Some package scripts reported errors (%s). On a running system that's usually a service that couldn't be restarted mid-update: restarting the computer takes care of it. The log has the details.", strings.Join(scripts, ", ")))
	}
	if stale {
		notes = append(notes, "Running programs still use files the update replaced: restart them, or the computer, to use the new versions.")
	}
	return notes, reboot
}

// pkgName drops the version and architecture: systemd-262.2-2.1.x86_64 is systemd.
func pkgName(nvra string) string {
	parts := strings.Split(nvra, "-")
	if len(parts) > 2 {
		return strings.Join(parts[:len(parts)-2], "-")
	}
	return nvra
}
