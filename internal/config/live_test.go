package config

import (
	"errors"
	"reflect"
	"testing"

	"github.com/bbushvt/stay/internal/terminal"
)

// newLive starts real /bin/sh terminals for cfg in a temp dir and wraps them in a Live.
func newLive(t *testing.T, cfg *Config) (*Live, *terminal.Manager) {
	t.Helper()
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "HOME" {
			return dir
		}
		return ""
	}
	var defs []terminal.Def
	for _, tm := range cfg.Terminals {
		defs = append(defs, terminal.Def{ID: tm.ID, Config: terminal.Config{Name: tm.ID, Dir: dir, Command: "/bin/sh"}})
	}
	mgr, err := terminal.NewManager(defs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return NewLive(cfg, mgr, getenv, ""), mgr
}

func terms(ids ...string) []Terminal {
	var out []Terminal
	for _, id := range ids {
		out = append(out, Terminal{ID: id})
	}
	return out
}

func pn(id string) Node { return Node{Kind: "pane", Terminal: id} }

func split(dir string, size float64, ch ...Node) Node {
	return Node{Kind: "split", Direction: dir, Size: size, Children: ch}
}

func tab(title string, root Node) Tab { return Tab{Title: title, Root: root} }

func ids(ts []Terminal) []string {
	out := []string{}
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

func TestRemoveTerminal(t *testing.T) {
	sized := func(id string, s float64) Node { n := pn(id); n.Size = s; return n }
	cases := map[string]struct {
		cfg       *Config
		remove    string
		wantTabs  []Tab
		wantTerms []string
		wantErr   error
	}{
		"two-child split collapses to sibling with split's size": {
			cfg:       &Config{Terminals: terms("a", "b", "c"), Tabs: []Tab{tab("T", split("horizontal", 0, pn("c"), split("vertical", 40, pn("a"), pn("b"))))}},
			remove:    "a",
			wantTabs:  []Tab{tab("T", split("horizontal", 0, pn("c"), sized("b", 40)))},
			wantTerms: []string{"b", "c"},
		},
		"nested collapse keeps outer sizes": {
			cfg:       &Config{Terminals: terms("a", "b", "c"), Tabs: []Tab{tab("T", split("horizontal", 0, sized("a", 30), split("vertical", 70, pn("b"), pn("c"))))}},
			remove:    "b",
			wantTabs:  []Tab{tab("T", split("horizontal", 0, sized("a", 30), sized("c", 70)))},
			wantTerms: []string{"a", "c"},
		},
		"three-child split loses one and zeroes sizes": {
			cfg:       &Config{Terminals: terms("a", "b", "c"), Tabs: []Tab{tab("T", split("horizontal", 0, sized("a", 20), sized("b", 30), sized("c", 50)))}},
			remove:    "b",
			wantTabs:  []Tab{tab("T", split("horizontal", 0, pn("a"), pn("c")))},
			wantTerms: []string{"a", "c"},
		},
		"only pane of a tab drops the tab": {
			cfg:       &Config{Terminals: terms("a", "b"), Tabs: []Tab{tab("One", pn("a")), tab("Two", pn("b"))}},
			remove:    "a",
			wantTabs:  []Tab{tab("Two", pn("b"))},
			wantTerms: []string{"b"},
		},
		"unplaced terminal leaves tabs alone": {
			cfg:       &Config{Terminals: terms("a", "x"), Tabs: []Tab{tab("One", pn("a"))}},
			remove:    "x",
			wantTabs:  []Tab{tab("One", pn("a"))},
			wantTerms: []string{"a"},
		},
		"last shell refused": {
			cfg:       &Config{Terminals: terms("a"), Tabs: []Tab{tab("One", pn("a"))}},
			remove:    "a",
			wantTabs:  []Tab{tab("One", pn("a"))},
			wantTerms: []string{"a"},
			wantErr:   ErrLast,
		},
		"unknown id": {
			cfg:       &Config{Terminals: terms("a"), Tabs: []Tab{tab("One", pn("a"))}},
			remove:    "nope",
			wantTabs:  []Tab{tab("One", pn("a"))},
			wantTerms: []string{"a"},
			wantErr:   ErrNotFound,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			live, mgr := newLive(t, c.cfg)
			before := ids(c.cfg.Terminals)
			lay, err := live.RemoveTerminal(c.remove)
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if c.wantErr != nil {
				for _, id := range before {
					if _, ok := mgr.Get(id); !ok {
						t.Errorf("%s was removed from the manager despite the error", id)
					}
				}
				lay = live.Layout()
			} else if _, ok := mgr.Get(c.remove); ok {
				t.Errorf("%s still in manager", c.remove)
			}
			if !reflect.DeepEqual(lay.Tabs, c.wantTabs) {
				t.Errorf("tabs = %+v, want %+v", lay.Tabs, c.wantTabs)
			}
			if got := ids(live.cfg.Terminals); !reflect.DeepEqual(got, c.wantTerms) {
				t.Errorf("terminals = %v, want %v", got, c.wantTerms)
			}
		})
	}
}

func TestRemoveTab(t *testing.T) {
	newCfg := func() *Config {
		return &Config{Terminals: terms("a", "b", "c", "x"), Tabs: []Tab{
			tab("One", split("horizontal", 0, pn("a"), pn("b"))), tab("Two", pn("c"))}}
	}
	t.Run("kills all shells of the tab", func(t *testing.T) {
		live, mgr := newLive(t, newCfg())
		lay, err := live.RemoveTab("b") // any terminal the tab shows
		if err != nil {
			t.Fatal(err)
		}
		if want := []Tab{tab("Two", pn("c"))}; !reflect.DeepEqual(lay.Tabs, want) {
			t.Errorf("tabs = %+v", lay.Tabs)
		}
		for _, id := range []string{"a", "b"} {
			if _, ok := mgr.Get(id); ok {
				t.Errorf("%s still running", id)
			}
		}
		for _, id := range []string{"c", "x"} {
			if _, ok := mgr.Get(id); !ok {
				t.Errorf("%s was removed", id)
			}
		}
		if got := ids(live.cfg.Terminals); !reflect.DeepEqual(got, []string{"c", "x"}) {
			t.Errorf("terminals = %v", got)
		}
	})
	t.Run("only tab refused", func(t *testing.T) {
		live, mgr := newLive(t, &Config{Terminals: terms("a"), Tabs: []Tab{tab("One", pn("a"))}})
		if _, err := live.RemoveTab("a"); !errors.Is(err, ErrLast) {
			t.Fatalf("err = %v", err)
		}
		if _, ok := mgr.Get("a"); !ok {
			t.Error("a was killed")
		}
		if len(live.Layout().Tabs) != 1 {
			t.Error("tab removed")
		}
	})
	t.Run("unplaced terminal has no tab", func(t *testing.T) {
		live, _ := newLive(t, newCfg())
		if _, err := live.RemoveTab("x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		live, _ := newLive(t, newCfg())
		if _, err := live.RemoveTab("nope"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestRemovePane(t *testing.T) {
	root := pn("a")
	if removePane(&root, "a") {
		t.Fatal("lone pane should disappear")
	}
	root = pn("a")
	if !removePane(&root, "zz") {
		t.Fatal("unrelated id must keep the node")
	}
}
