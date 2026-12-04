// Package terminal owns PTY-backed shell sessions. A Session lives independently
// of any websocket: clients subscribe and unsubscribe, the shell keeps running.
package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/creack/pty"
)

// subscriberQueue (a var so tests can shrink it) is how many output chunks a client may fall behind before it
// is dropped. The PTY reader never blocks on a slow client.
var subscriberQueue = 256

var osGetenv = os.Getenv

// How long, and how often, a WaitFor terminal looks for its program.
var (
	waitTimeout = 5 * time.Minute
	waitPoll    = time.Second
)

// killGrace is how long a removed shell gets to exit after SIGHUP before SIGKILL.
var killGrace = 2 * time.Second

var redrawNudgeDelay = 50 * time.Millisecond

// HistoryBytes is the per-session replay buffer size.
const HistoryBytes = 1 << 20

// Config describes how to start a session.
type Config struct {
	Name  string
	Shell string   // defaults to $SHELL, then /bin/bash
	Args  []string // defaults to ["-l"] when Shell is defaulted or has no args
	Dir   string   // defaults to DefaultDir()
	// Command, if set, is typed into the shell after it starts, so quitting it
	// leaves a usable prompt rather than a dead terminal.
	Command string
	// WaitFor, if set, names a program Command needs. The shell waits (up to
	// waitTimeout) for it to appear on PATH before running Command, so a
	// terminal created before a tool finishes installing still starts it.
	WaitFor string
	Env     []string // extra KEY=VALUE entries appended to the environment
	Cols    uint16
	Rows    uint16
}

// Session is a running shell attached to a PTY.
type Session struct {
	Name string

	ptmx *os.File
	cmd  *exec.Cmd

	mu     sync.Mutex
	subs   map[*Subscriber]struct{}
	closed bool
	hist   *ring
	cols   uint16
	rows   uint16

	done     chan struct{}
	exitCode int

	// sigMu guards reaped. Close and Kill signal under it, and readLoop sets
	// reaped under it before reaping the shell, so a signal never reaches a
	// reused pid, process group or session id.
	sigMu  sync.Mutex
	reaped bool
	// signal sends sig to pid (negative: a process group); a field so tests
	// can observe what Close and Kill would signal.
	signal func(pid int, sig syscall.Signal) error
}

// Subscriber receives live PTY output. C is closed when the session exits or
// the subscriber is dropped for being too slow; check Session.Done to tell which.
type Subscriber struct {
	C <-chan []byte

	ch   chan []byte
	sess *Session
}

// Start spawns the shell and begins reading its output.
func Start(cfg Config) (*Session, error) {
	shell := cfg.Shell
	args := cfg.Args
	if shell == "" {
		shell = os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/bash"
		}
		if args == nil {
			args = []string{"-l"}
		}
	}
	dir := cfg.Dir
	if dir == "" {
		dir = DefaultDir(osGetenv)
	}
	cols, rows := cfg.Cols, cfg.Rows
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}

	cmd := exec.Command(shell, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = append(cmd.Env, cfg.Env...)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	if ptmx, err = pollable(ptmx); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}

	s := &Session{
		Name: cfg.Name,
		ptmx: ptmx,
		cmd:  cmd,
		subs: make(map[*Subscriber]struct{}),
		hist: newRing(HistoryBytes),
		cols: cols,
		rows: rows,
		done: make(chan struct{}),

		signal: syscall.Kill,
	}
	go s.readLoop()
	if cfg.Command != "" {
		// The tty buffers this until the shell reads its first line.
		_, _ = ptmx.Write([]byte(startupLine(cfg) + "\n"))
	}
	return s, nil
}

func (s *Session) readLoop() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			s.broadcast(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			break // EIO once the child side closes, or closed by Close()
		}
	}

	// Wait for the shell to exit without reaping it, then stop signalling
	// before its pid is released.
	waitExited(s.cmd.Process.Pid)
	s.sigMu.Lock()
	s.reaped = true
	s.sigMu.Unlock()
	err := s.cmd.Wait()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode() // -1 when killed by a signal
	}

	s.mu.Lock()
	s.exitCode = code
	s.closed = true
	// done must close before subscriber channels so a subscriber seeing its
	// channel close can reliably tell "session exited" from "dropped".
	close(s.done)
	for sub := range s.subs {
		close(sub.ch)
		delete(s.subs, sub)
	}
	s.mu.Unlock()
	s.ptmx.Close()
}

func (s *Session) broadcast(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hist.write(p)
	for sub := range s.subs {
		select {
		case sub.ch <- p:
		default: // too slow: drop it, it can reconnect
			close(sub.ch)
			delete(s.subs, sub)
		}
	}
}

// Subscribe attaches a new output listener without history. If the session has
// already exited the returned channel is closed immediately.
func (s *Session) Subscribe() *Subscriber {
	_, sub := s.Attach()
	return sub
}

// Attach atomically snapshots recent output and subscribes to what follows, so
// the replay and live stream have no gap or overlap.
func (s *Session) Attach() ([]byte, *Subscriber) {
	ch := make(chan []byte, subscriberQueue)
	sub := &Subscriber{C: ch, ch: ch, sess: s}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.hist.snapshot()
	if s.closed {
		close(ch)
		return snap, sub
	}
	s.subs[sub] = struct{}{}
	return snap, sub
}

// Close detaches the subscriber. Safe to call more than once and after the
// session has dropped it.
func (sub *Subscriber) Close() {
	s := sub.sess
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[sub]; ok {
		delete(s.subs, sub)
		close(sub.ch)
	}
}

// Write sends input to the shell.
func (s *Session) Write(p []byte) (int, error) { return s.ptmx.Write(p) }

// Resize sets the PTY size; the kernel signals SIGWINCH if it changed.
func (s *Session) Resize(cols, rows uint16) error {
	s.mu.Lock()
	s.cols, s.rows = cols, rows
	s.mu.Unlock()
	return s.setsize(cols, rows)
}

// Redraw sets the size like Resize but guarantees the foreground program gets
// a SIGWINCH: the kernel only signals on an actual change, so if the size is
// unchanged it is briefly shrunk by one column first.
func (s *Session) Redraw(cols, rows uint16) error {
	s.mu.Lock()
	same := s.cols == cols && s.rows == rows
	s.mu.Unlock()
	if same && cols > 1 {
		if err := s.setsize(cols-1, rows); err != nil {
			return err
		}
		time.Sleep(redrawNudgeDelay) // let the signal be delivered before restoring
	}
	return s.Resize(cols, rows)
}

// Done is closed once the shell has exited and its output has been read.
func (s *Session) Done() <-chan struct{} { return s.done }

// ExitCode is valid after Done is closed. -1 means killed by a signal.
func (s *Session) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode
}

// Close hangs up the shell's process group (only processes STAY started). It
// does nothing once the shell has been reaped: its pid may belong to someone
// else by then.
func (s *Session) Close() {
	s.sigMu.Lock()
	defer s.sigMu.Unlock()
	if s.reaped || s.cmd.Process == nil || s.cmd.Process.Pid <= 1 {
		return
	}
	_ = s.signal(-s.cmd.Process.Pid, syscall.SIGHUP)
}

// Kill force-kills the shell's whole session: every process whose session id
// is the shell's pid (that covers jobs in their own process groups, and stays
// valid after the shell itself died because it is not reaped yet), plus the
// shell's process group and the PTY's foreground group. Then it closes the
// PTY, so the session ends even if a process escaped with setsid and still
// holds the terminal. Like Close it does nothing once the shell is reaped.
func (s *Session) Kill() {
	s.sigMu.Lock()
	if !s.reaped && s.cmd.Process != nil && s.cmd.Process.Pid > 1 {
		pid := s.cmd.Process.Pid
		fg := s.foregroundPgrp() // 0 once the shell (session leader) is gone
		_ = s.signal(-pid, syscall.SIGKILL)
		for _, p := range sessionMembers(pid) {
			_ = s.signal(p, syscall.SIGKILL)
		}
		if fg > 1 {
			_ = s.signal(-fg, syscall.SIGKILL)
		}
	}
	s.sigMu.Unlock()
	_ = s.ptmx.Close() // wakes readLoop; it closes it again harmlessly
}

// sessionMembers lists the pids (> 1, not this process) whose session id is
// sid, read from /proc/<pid>/stat.
func sessionMembers(sid int) []int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // exited meanwhile
		}
		if got, ok := statSession(string(b)); ok && got == sid {
			out = append(out, pid)
		}
	}
	return out
}

// statSession extracts the session id from a /proc/<pid>/stat line:
// "pid (comm) state ppid pgrp session ...". comm may contain spaces and ')'.
func statSession(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 4 {
		return 0, false
	}
	sid, err := strconv.Atoi(f[3])
	return sid, err == nil
}

// waitExited blocks until pid has exited, leaving it unreaped (WNOWAIT).
func waitExited(pid int) {
	const pPID = 1
	var info [128]byte // siginfo_t
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info[0])), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if errno != syscall.EINTR {
			return
		}
	}
}

// pollable replaces f with a non-blocking, poller-backed duplicate. creack/pty
// leaves the master in blocking mode, where Close cannot wake a pending Read;
// Kill relies on that wake-up. Never call Fd() on the result: it would switch
// the descriptor back to blocking.
func pollable(f *os.File) (*os.File, error) {
	defer f.Close()
	rc, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	nfd := -1
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		r, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_DUPFD_CLOEXEC, 0)
		nfd, errno = int(r), e
	}); err != nil {
		return nil, err
	}
	if errno != 0 {
		return nil, errno
	}
	if err := syscall.SetNonblock(nfd, true); err != nil {
		syscall.Close(nfd)
		return nil, err
	}
	return os.NewFile(uintptr(nfd), f.Name()), nil
}

// setsize is pty.Setsize without Fd() (see pollable).
func (s *Session) setsize(cols, rows uint16) error {
	ws := pty.Winsize{Cols: cols, Rows: rows}
	return s.ioctl(syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
}

// foregroundPgrp returns the PTY's foreground process group (TIOCGPGRP), or 0.
func (s *Session) foregroundPgrp() int {
	var pgrp int32
	if err := s.ioctl(syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&pgrp))); err != nil {
		return 0
	}
	return int(pgrp)
}

func (s *Session) ioctl(req, arg uintptr) error {
	rc, err := s.ptmx.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg)
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// startupLine is the text typed into the shell for cfg.Command. With WaitFor
// it is prefixed by a POSIX loop that polls PATH inside the shell itself, so
// the check sees the same PATH, aliases and functions the command will. On
// timeout the command runs anyway and reports its own "not found".
func startupLine(cfg Config) string {
	if cfg.WaitFor == "" {
		return cfg.Command
	}
	prog := "'" + strings.ReplaceAll(cfg.WaitFor, "'", `'\''`) + "'"
	secs := strconv.FormatFloat(waitPoll.Seconds(), 'f', -1, 64)
	tries := int(waitTimeout / waitPoll)
	return fmt.Sprintf("if ! command -v %[1]s >/dev/null 2>&1; then echo \"stay: waiting for \"%[1]s\"...\"; "+
		"stay_n=0; while ! command -v %[1]s >/dev/null 2>&1 && [ \"$stay_n\" -lt %[3]d ]; do sleep %[2]s; stay_n=$((stay_n+1)); done; unset stay_n; fi; %[4]s",
		prog, secs, tries, cfg.Command)
}
