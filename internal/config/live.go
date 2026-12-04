package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/bbushvt/stay/internal/terminal"
)

// Live is the running layout: the loaded Config plus the terminals added to it
// from the browser. Every browser sees the same Live; Save and YAML turn it back
// into a layout file.
type Live struct {
	mu     sync.Mutex
	cfg    *Config
	terms  *terminal.Manager
	getenv func(string) string
	path   string // where Save writes
}

// NewLive wraps cfg, whose terminals terms is already running. path is where
// Save writes; empty disables saving.
func NewLive(cfg *Config, terms *terminal.Manager, getenv func(string) string, path string) *Live {
	return &Live{cfg: cfg, terms: terms, getenv: getenv, path: path}
}

// NewTerminal is what the browser supplies for a shell it adds. The id is
// generated from the name.
type NewTerminal struct {
	Name    string
	Dir     string
	Command string
}

// ErrInvalid wraps problems with a request (bad input), as opposed to failures.
var ErrInvalid = errors.New("invalid")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Layout is the frontend's view of the current tabs.
func (l *Live) Layout() Layout {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.clone().Layout(l.getenv)
}

// AddTab starts a new shell and shows it in a new tab at the end.
func (l *Live) AddTab(title string, t NewTerminal) (Layout, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Layout{}, invalid("tab title is required")
	}
	return l.add(t, func(c *Config, id string) error {
		c.Tabs = append(c.Tabs, Tab{Title: title, Root: Node{Kind: "pane", Terminal: id}})
		return nil
	})
}

// Split starts a new shell next to the pane showing terminal `beside`, to its
// right (horizontal) or below it (vertical).
func (l *Live) Split(beside, direction string, t NewTerminal) (Layout, error) {
	if direction != "horizontal" && direction != "vertical" {
		return Layout{}, invalid("direction must be horizontal or vertical")
	}
	return l.add(t, func(c *Config, id string) error {
		for i := range c.Tabs {
			if splitPane(&c.Tabs[i].Root, beside, direction, id) {
				return nil
			}
		}
		return invalid("no pane shows terminal %q", beside)
	})
}

// add validates a candidate config with the new terminal, starts it, and only
// then adopts the candidate, so a bad request changes nothing.
func (l *Live) add(t NewTerminal, place func(c *Config, id string) error) (Layout, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.cfg.clone()
	name := strings.TrimSpace(t.Name)
	if name == "" {
		return Layout{}, invalid("shell name is required")
	}
	term := Terminal{ID: uniqueID(name, next.Terminals), Name: name, Dir: strings.TrimSpace(t.Dir), Command: strings.TrimSpace(t.Command)}
	next.Terminals = append(next.Terminals, term)
	if err := place(next, term.ID); err != nil {
		return Layout{}, err
	}
	if err := next.Validate(); err != nil {
		return Layout{}, invalid("%v", err)
	}
	dir, err := ResolveDir(term.Dir, terminal.DefaultDir(l.getenv), l.getenv)
	if err != nil {
		return Layout{}, invalid("%v", err)
	}
	if err := l.terms.Add(terminal.Def{ID: term.ID, Config: terminal.Config{Name: name, Dir: dir, Command: term.Command}}); err != nil {
		return Layout{}, err
	}
	l.cfg = next
	return next.clone().Layout(l.getenv), nil
}

// splitPane replaces the pane showing id with a split of it and the new pane,
// or appends to the parent when that is already a split in the same direction.
func splitPane(n *Node, id, direction, newID string) bool {
	if n.Kind == "pane" {
		if n.Terminal != id {
			return false
		}
		*n = Node{Kind: "split", Direction: direction, Size: n.Size, Children: []Node{
			{Kind: "pane", Terminal: id}, {Kind: "pane", Terminal: newID},
		}}
		return true
	}
	for i := range n.Children {
		ch := &n.Children[i]
		if ch.Kind == "pane" && ch.Terminal == id && n.Direction == direction {
			// Sizes are percentages of the parent: give the newcomer an even share
			// by dropping them, so siblings keep their relative proportions.
			for j := range n.Children {
				n.Children[j].Size = 0
			}
			n.Children = append(n.Children[:i+1], append([]Node{{Kind: "pane", Terminal: newID}}, n.Children[i+1:]...)...)
			return true
		}
		if splitPane(ch, id, direction, newID) {
			return true
		}
	}
	return false
}

// uniqueID turns a display name into a URL-safe id not already in use.
func uniqueID(name string, existing []Terminal) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	base := strings.TrimRight(b.String(), "-")
	if base == "" {
		base = "shell"
	}
	taken := map[string]bool{}
	for _, t := range existing {
		taken[t.ID] = true
	}
	id := base
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

const savedHeader = "# STAY layout, saved from the browser. See examples/layout.yaml for the options.\n"

// YAML renders the current layout as a layout file.
func (l *Live) YAML() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.marshal()
}

func (c *Config) marshal() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(savedHeader)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// Save writes the current layout to the config path, keeping the previous file
// as <path>.bak. It returns the path written.
func (l *Live) Save() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.path == "" {
		return "", errors.New("no config path to save to")
	}
	b, err := l.cfg.marshal()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return "", err
	}
	if old, err := os.ReadFile(l.path); err == nil {
		if err := os.WriteFile(l.path+".bak", old, 0o644); err != nil {
			return "", err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.path), ".layout-*.yaml")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return "", err
	}
	return l.path, os.Rename(tmp.Name(), l.path)
}

func (n Node) clone() Node {
	n.Children = append([]Node(nil), n.Children...)
	for i := range n.Children {
		n.Children[i] = n.Children[i].clone()
	}
	return n
}

func (c *Config) clone() *Config {
	out := *c
	out.Terminals = append([]Terminal(nil), c.Terminals...)
	out.Tabs = append([]Tab(nil), c.Tabs...)
	for i := range out.Tabs {
		out.Tabs[i].Root = out.Tabs[i].Root.clone()
	}
	return &out
}
