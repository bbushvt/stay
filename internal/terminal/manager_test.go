package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
		// The marker is computed so the tty echo of this line can't match it.
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: t.TempDir(), Command: "trap '' HUP; echo ready-$((1+1)); sleep 300"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")
	t.Cleanup(a.Kill) // no-op once the shell is reaped

	// Wait until the trap is set and the foreground job is about to start.
	snap, sub := a.Attach()
	defer sub.Close()
	got := string(snap)
	deadline := time.After(3 * time.Second)
	for !strings.Contains(got, "ready-2") {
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

// waitMatch reads sub (after snap) until re matches the output and returns
// the submatches.
func waitMatch(t *testing.T, snap []byte, sub *Subscriber, re *regexp.Regexp) []string {
	t.Helper()
	got := string(snap)
	deadline := time.After(3 * time.Second)
	for {
		if m := re.FindStringSubmatch(got); m != nil {
			return m
		}
		select {
		case b, ok := <-sub.C:
			if !ok {
				t.Fatalf("session ended before %v; got %q", re, got)
			}
			got += string(b)
		case <-deadline:
			t.Fatalf("no %v; got %q", re, got)
		}
	}
}

// startTime is field 22 of /proc/pid/stat, which tells a process apart from
// a later one that reuses its pid.
func startTime(pid int) (string, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", false
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(f) < 20 {
		return "", false
	}
	return f[19], true
}

// running reports whether pid exists and is not a zombie.
func running(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return len(f) > 0 && f[0] != "Z"
}

// killOnCleanup SIGKILLs pid when the test ends, but only if it is still the
// same process the test started.
func killOnCleanup(t *testing.T, pid int) {
	t.Helper()
	st, ok := startTime(pid)
	if !ok || pid <= 1 {
		t.Fatalf("process %d not found", pid)
	}
	t.Cleanup(func() {
		if now, ok := startTime(pid); ok && now == st {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

// Bash and zsh die on SIGHUP. Once the session leader is gone the kernel clears
// the tty's foreground group, so a foreground job that ignores HUP can only be
// found by its session id.
func TestRemoveKillsHupIgnoringJobOfDeadShell(t *testing.T) {
	old := killGrace
	killGrace = 200 * time.Millisecond
	defer func() { killGrace = old }()
	m, err := NewManager([]Def{
		// The outer sh keeps the default SIGHUP action; its foreground job ignores it.
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: t.TempDir(), Command: `sh -c 'trap "" HUP; echo fg=$$; exec sleep 300'`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")
	snap, sub := a.Attach()
	defer sub.Close()
	fg, _ := strconv.Atoi(waitMatch(t, snap, sub, regexp.MustCompile(`fg=(\d+)`))[1])
	killOnCleanup(t, fg)
	time.Sleep(100 * time.Millisecond) // let it exec sleep

	m.Remove("a")
	waitDone(t, a)
	// Done alone could also mean Kill closed the PTY; check the job died.
	for end := time.Now().Add(2 * time.Second); running(fg); {
		if time.Now().After(end) {
			t.Fatalf("foreground job %d survived", fg)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A process that left the session (setsid) but still holds the PTY can't be
// killed by session; Kill closes the PTY so the session still ends.
func TestRemoveEndsSessionDespiteEscapedProcess(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	old := killGrace
	killGrace = 200 * time.Millisecond
	defer func() { killGrace = old }()
	m, err := NewManager([]Def{
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: t.TempDir(), Command: `setsid -f sh -c 'echo esc=$$; exec sleep 300'`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")
	snap, sub := a.Attach()
	defer sub.Close()
	esc, _ := strconv.Atoi(waitMatch(t, snap, sub, regexp.MustCompile(`esc=(\d+)`))[1])
	killOnCleanup(t, esc) // it escaped the session, so Remove leaves it running
	time.Sleep(100 * time.Millisecond)

	m.Remove("a")
	waitDone(t, a)
}

// An exited shell's pid was reaped and may belong to someone else by now.
func TestRemoveExitedShellSendsNoSignal(t *testing.T) {
	m, err := NewManager([]Def{
		{ID: "a", Config: Config{Shell: "/bin/sh", Dir: t.TempDir()}},
		{ID: "b", Config: Config{Shell: "/bin/sh", Dir: t.TempDir()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a, _ := m.Get("a")
	a.Write([]byte("exit\n"))
	waitDone(t, a)

	var mu sync.Mutex
	var sent []string
	a.signal = func(pid int, sig syscall.Signal) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, fmt.Sprintf("kill(%d, %v)", pid, sig))
		return nil
	}
	m.Remove("a")
	a.Close()
	a.Kill()
	time.Sleep(50 * time.Millisecond) // any stray kill goroutine
	mu.Lock()
	defer mu.Unlock()
	if len(sent) > 0 {
		t.Fatalf("signalled an exited shell: %v", sent)
	}
}
