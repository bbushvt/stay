package terminal

import (
	"strings"
	"testing"
	"time"
)

func TestManagerRejectsBadDefs(t *testing.T) {
	dir := t.TempDir()
	mk := func(id string) Def { return Def{ID: id, Config: Config{Shell: "/bin/sh", Dir: dir}} }
	if _, err := NewManager([]Def{mk("a"), mk("a")}); err == nil {
		t.Error("duplicate ids accepted")
	}
	if _, err := NewManager([]Def{mk("")}); err == nil {
		t.Error("empty id accepted")
	}
}

func TestManagerListOrderAndExit(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager([]Def{
		{ID: "b", Config: Config{Name: "B", Shell: "/bin/sh", Dir: dir}},
		{ID: "a", Config: Config{Name: "A", Shell: "/bin/sh", Dir: dir}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	l := m.List()
	if len(l) != 2 || l[0].ID != "b" || l[1].ID != "a" || l[0].Dir != dir {
		t.Fatalf("list: %+v", l)
	}
	s, _ := m.Get("a")
	s.Write([]byte("exit 4\n"))
	<-s.Done()
	if l := m.List(); !l[1].Exited || l[1].ExitCode != 4 || l[0].Exited {
		t.Fatalf("after exit: %+v", l)
	}
	if err := m.Restart("b"); err != ErrRunning {
		t.Fatalf("restart running: %v", err)
	}
}

func waitDone(t *testing.T, s *Session) {
	t.Helper()
	select {
	case <-s.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("session did not exit")
	}
}

func TestRemoveForgetsAndStops(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager([]Def{
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: dir}},
		{ID: "b", Config: Config{Shell: "/bin/sh", Dir: dir}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")
	m.Remove("a", "nope")
	if _, ok := m.Get("a"); ok {
		t.Error("a still present")
	}
	if l := m.List(); len(l) != 1 || l[0].ID != "b" {
		t.Fatalf("list: %+v", l)
	}
	waitDone(t, a)
}

func TestRemoveKillsHupIgnoringShell(t *testing.T) {
	old := killGrace
	killGrace = 200 * time.Millisecond
	defer func() { killGrace = old }()
	m, err := NewManager([]Def{
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: t.TempDir(), Command: "trap '' HUP; echo ready-$$; sleep 300"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")

	// Wait until the trap is set and the foreground job is about to start.
	snap, sub := a.Attach()
	defer sub.Close()
	got := string(snap)
	deadline := time.After(3 * time.Second)
	for !strings.Contains(got, "ready-") {
		select {
		case b, ok := <-sub.C:
			if !ok {
				t.Fatal("session ended before ready")
			}
			got += string(b)
		case <-deadline:
			t.Fatalf("no ready marker; got %q", got)
		}
	}
	time.Sleep(100 * time.Millisecond) // let sh fork sleep

	// sleep ignores HUP and, under job control, is in its own process group,
	// so only a kill of the foreground group can end it. Done closing proves
	// every PTY slave holder (including that sleep) is gone.
	m.Remove("a")
	waitDone(t, a)
}
