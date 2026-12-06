package update

import (
	"bytes"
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
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, "", err
	}
	logPath := filepath.Join(logDir, "dup-"+time.Now().Format("2006-01-02-150405")+".xml")
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", err
	}
	var stderr bytes.Buffer
	args := []string{"-n"}
	if password != "" {
		args = []string{"-S", "-p", ""}
	}
	args = append(args, "zypper", "--non-interactive", "--no-refresh", "--xmlout", "dup", "--auto-agree-with-licenses")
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
				r.Problems = p.Problems
			}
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
