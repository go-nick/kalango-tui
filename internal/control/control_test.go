package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kalango.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go Serve(ln, func(r Request) Response {
		if r.Method == "fail" {
			return Response{ID: r.ID, Error: "AI access is off"}
		}
		var p struct{ Name string }
		json.Unmarshal(r.Params, &p)
		out, _ := json.Marshal(map[string]string{"hello": p.Name})
		return Response{ID: r.ID, Result: out}
	})

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("socket permissions %v, want 0600", info.Mode().Perm())
	}

	c, err := Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, err := c.Call("greet", map[string]string{"Name": "kalango"})
	if err != nil || string(got) != `{"hello":"kalango"}` {
		t.Fatalf("got %s, %v", got, err)
	}
	if _, err := c.Call("fail", nil); err == nil || err.Error() != "AI access is off" {
		t.Fatalf("error not passed through: %v", err)
	}
	// Two requests on one connection, answered in order
	if _, err := c.Call("greet", nil); err != nil {
		t.Fatal(err)
	}

	// A second kalango can't take the socket while the first answers
	if _, err := Listen(path); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("got %v, want ErrAlreadyRunning", err)
	}
}

func TestDialWithNothingRunning(t *testing.T) {
	if _, err := Dial(filepath.Join(t.TempDir(), "none.sock")); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("got %v", err)
	}
}

func TestStaleSocketReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kalango.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash: the listener goes, the file stays
	ln.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	ln.Close()
	ln2, err := Listen(path)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	ln2.Close()
}
