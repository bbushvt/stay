package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, s string) (*Config, error) {
	t.Helper()
	return Parse(strings.NewReader(s))
}

func TestParseExample(t *testing.T) {
	f, err := os.Open("../../examples/layout.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Terminals) != 4 || len(c.Tabs) != 2 {
		t.Fatalf("got %d terminals, %d tabs", len(c.Terminals), len(c.Tabs))
	}
	if dirs := []string{c.Terminals[2].Dir, c.Terminals[3].Dir}; dirs[0] != "." || dirs[1] != "~" {
		t.Fatalf("example dirs not parsed as written (is ~ quoted?): %q", dirs)
	}
	root := c.Tabs[1].Root
	if root.Kind != "split" || root.Direction != "horizontal" || len(root.Children) != 2 {
		t.Fatalf("bad root: %+v", root)
	}
	if inner := root.Children[1]; inner.Kind != "split" || inner.Direction != "vertical" || inner.Children[1].Terminal != "logs" {
		t.Fatalf("bad nested split: %+v", inner)
	}
	if c.Tabs[0].Root.Kind != "pane" || c.Tabs[0].Root.Terminal != "claude" {
		t.Fatalf("bare string should be a pane: %+v", c.Tabs[0].Root)
	}
}

func TestDefaultIsValid(t *testing.T) {
	for _, claude := range []bool{true, false} {
		if err := Default(claude).Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidationErrors(t *testing.T) {
	cases := map[string]struct{ yaml, want string }{
		"empty":               {"", "empty"},
		"no terminals":        {"tabs: [{title: a, root: x}]", "no terminals"},
		"no tabs":             {"terminals: [{id: a}]", "no tabs"},
		"dup id":              {"terminals: [{id: a}, {id: a}]\ntabs: [{title: t, root: a}]", "duplicate"},
		"missing id":          {"terminals: [{name: a}]\ntabs: [{title: t, root: a}]", "id is required"},
		"bad id":              {"terminals: [{id: 'a b'}]\ntabs: [{title: t, root: 'a b'}]", "may not contain"},
		"unknown ref":         {"terminals: [{id: a}]\ntabs: [{title: t, root: b}]", `unknown terminal "b"`},
		"no title":            {"terminals: [{id: a}]\ntabs: [{root: a}]", "title is required"},
		"bad split":           {"terminals: [{id: a},{id: b}]\ntabs: [{title: t, root: {split: diagonal, children: [a, b]}}]", "horizontal"},
		"one child":           {"terminals: [{id: a}]\ntabs: [{title: t, root: {split: horizontal, children: [a]}}]", "at least 2"},
		"pane+split":          {"terminals: [{id: a}]\ntabs: [{title: t, root: {pane: a, split: horizontal}}]", "exactly one"},
		"used twice":          {"terminals: [{id: a}]\ntabs: [{title: t, root: a}, {title: u, root: a}]", "once"},
		"size 0":              {"terminals: [{id: a},{id: b}]\ntabs: [{title: t, root: {split: horizontal, children: [{pane: a, size: 0}, b]}}]", "greater than 0"},
		"size 100":            {"terminals: [{id: a},{id: b}]\ntabs: [{title: t, root: {split: horizontal, children: [{pane: a, size: 100}, b]}}]", "less than 100"},
		"size on root":        {"terminals: [{id: a}]\ntabs: [{title: t, root: {pane: a, size: 50}}]", "child of a split"},
		"sizes != 100":        {"terminals: [{id: a},{id: b}]\ntabs: [{title: t, root: {split: horizontal, children: [{pane: a, size: 30}, {pane: b, size: 30}]}}]", "add up to 100"},
		"no room":             {"terminals: [{id: a},{id: b},{id: c}]\ntabs: [{title: t, root: {split: horizontal, children: [{pane: a, size: 60}, {pane: b, size: 40}, c]}}]", "no room"},
		"wait_for no command": {"terminals: [{id: a, wait_for: claude}]\ntabs: [{title: t, root: a}]", "needs a command"},
		"wait_for bad chars":  {"terminals: [{id: a, command: x, wait_for: 'a b; rm'}]\ntabs: [{title: t, root: a}]", "program name"},
		"typo field":          {"terminals: [{id: a, comand: ls}]\ntabs: [{title: t, root: a}]", "comand"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parse(t, tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestUnplaced(t *testing.T) {
	c, err := parse(t, "terminals: [{id: a}, {id: b}]\ntabs: [{title: t, root: a}]")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Unplaced(); len(got) != 1 || got[0] != "b" {
		t.Fatalf("unplaced = %v", got)
	}
}

func TestResolveDir(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, "repo")
	for _, d := range []string{base, filepath.Join(base, "sub"), filepath.Join(home, "other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"HOME": home, "PROJ": "other"}
	getenv := func(k string) string { return env[k] }

	ok := map[string]string{
		"":                           base,
		".":                          base,
		"sub":                        filepath.Join(base, "sub"),
		"~":                          home,
		"~/other":                    filepath.Join(home, "other"),
		"$HOME/other":                filepath.Join(home, "other"),
		"${HOME}/$PROJ":              filepath.Join(home, "other"),
		filepath.Join(home, "other"): filepath.Join(home, "other"),
	}
	for in, want := range ok {
		got, err := ResolveDir(in, base, getenv)
		if err != nil || filepath.Clean(got) != want {
			t.Errorf("ResolveDir(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ResolveDir("nope", base, getenv); err == nil {
		t.Error("missing dir should be an error")
	}
}

func TestDefsAndLayout(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "stay"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": home, "CODER_GIT_REPO_URL": "https://github.com/x/stay.git", "CODER_WORKSPACE_NAME": "ws1"}
	getenv := func(k string) string { return env[k] }

	c := Default(true)
	defs, err := c.Defs(getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 3 || defs[0].ID != "claude" || defs[0].Command != "claude" || defs[0].Dir != filepath.Join(home, "stay") {
		t.Fatalf("defs: %+v", defs)
	}
	if l := c.Layout(getenv); l.Workspace != "ws1" || len(l.Tabs) != 2 {
		t.Fatalf("layout: %+v", l)
	}

	c3, err := parse(t, "terminals: [{id: w, command: claude, wait_for: claude}]\ntabs: [{title: t, root: w}]")
	if err != nil {
		t.Fatal(err)
	}
	if d3, _ := c3.Defs(getenv); d3[0].WaitFor != "claude" {
		t.Errorf("wait_for not passed to terminal config: %+v", d3[0])
	}

	// Name falls back to id.
	c2, _ := parse(t, "terminals: [{id: solo}]\ntabs: [{title: t, root: solo}]")
	d2, _ := c2.Defs(getenv)
	if d2[0].Name != "solo" {
		t.Errorf("name fallback: %q", d2[0].Name)
	}
}

func TestLoadErrorIncludesPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.yaml")
	os.WriteFile(p, []byte("terminals: []\n"), 0o644)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "bad.yaml") {
		t.Fatalf("err = %v", err)
	}
}

func TestAllExamplesValid(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.yaml")
	if len(files) < 2 {
		t.Fatalf("expected example files, found %v", files)
	}
	for _, f := range files {
		if _, err := Load(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// Layout examples in the README must stay valid.
func TestReadmeLayoutExamples(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, block := range strings.Split(string(b), "```yaml\n")[1:] {
		block, _, _ = strings.Cut(block, "```")
		if !strings.Contains(block, "terminals:") {
			continue
		}
		n++
		if _, err := Parse(strings.NewReader(block)); err != nil {
			t.Errorf("README layout block %d invalid: %v\n%s", n, err, block)
		}
	}
	if n == 0 {
		t.Fatal("no layout blocks found in README")
	}
}

func TestSizes(t *testing.T) {
	c, err := parse(t, `
terminals: [{id: a}, {id: b}, {id: c}]
tabs:
  - title: t
    root:
      split: horizontal
      children:
        - {pane: a, size: 30}
        - split: vertical
          size: 70
          children: [{pane: b, size: 25.5}, c]
`)
	if err != nil {
		t.Fatal(err)
	}
	root := c.Tabs[0].Root
	if root.Children[0].Size != 30 || root.Children[1].Size != 70 || root.Children[1].Children[0].Size != 25.5 || root.Children[1].Children[1].Size != 0 {
		t.Fatalf("sizes not parsed: %+v", root)
	}
}

func TestLayoutJSONIncludesSize(t *testing.T) {
	c, err := parse(t, "terminals: [{id: a}, {id: b}]\ntabs: [{title: t, root: {split: horizontal, children: [{pane: a, size: 30}, b]}}]")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c.Layout(func(string) string { return "" }))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"terminal":"a","size":30`) || strings.Count(string(b), `"size"`) != 1 {
		t.Fatalf("unexpected JSON: %s", b)
	}
}

func TestPasteSettings(t *testing.T) {
	base := "terminals: [{id: a}]\ntabs: [{title: A, root: a}]\n"
	c, err := Parse(strings.NewReader(base))
	if err != nil {
		t.Fatal(err)
	}
	if c.Paste.MaxBytes() != 20<<20 || c.Paste.Retention() != 24*time.Hour {
		t.Errorf("defaults = %d, %v", c.Paste.MaxBytes(), c.Paste.Retention())
	}
	c, err = Parse(strings.NewReader(base + "paste: {max_size_mb: 5, retention_hours: 2}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Paste.MaxBytes() != 5<<20 || c.Paste.Retention() != 2*time.Hour {
		t.Errorf("set = %d, %v", c.Paste.MaxBytes(), c.Paste.Retention())
	}
	for _, bad := range []string{"max_size_mb: 0", "max_size_mb: 5000", "retention_hours: 0", "retention: 5"} {
		if _, err := Parse(strings.NewReader(base + "paste: {" + bad + "}\n")); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	f, err := os.Open("../../examples/layout.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.marshal()
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(strings.NewReader(string(b)))
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if !reflect.DeepEqual(c, again) {
		t.Fatalf("round trip changed the config:\n%s", b)
	}
}

func TestSplitPane(t *testing.T) {
	pane := func(id string) Node { return Node{Kind: "pane", Terminal: id} }
	cases := map[string]struct {
		root      Node
		direction string
		want      Node
	}{
		"lone pane becomes a split": {
			pane("a"), "vertical",
			Node{Kind: "split", Direction: "vertical", Children: []Node{pane("a"), pane("n")}},
		},
		"same direction joins the parent": {
			Node{Kind: "split", Direction: "horizontal", Children: []Node{pane("a"), pane("b")}}, "horizontal",
			Node{Kind: "split", Direction: "horizontal", Children: []Node{pane("a"), pane("n"), pane("b")}},
		},
		"other direction nests": {
			Node{Kind: "split", Direction: "horizontal", Children: []Node{pane("a"), pane("b")}}, "vertical",
			Node{Kind: "split", Direction: "horizontal", Children: []Node{
				{Kind: "split", Direction: "vertical", Children: []Node{pane("a"), pane("n")}}, pane("b")}},
		},
		"nested split keeps its size": {
			Node{Kind: "split", Direction: "horizontal", Children: []Node{
				{Kind: "pane", Terminal: "a", Size: 30}, {Kind: "pane", Terminal: "b", Size: 70}}}, "vertical",
			Node{Kind: "split", Direction: "horizontal", Children: []Node{
				{Kind: "split", Direction: "vertical", Size: 30, Children: []Node{pane("a"), pane("n")}}, {Kind: "pane", Terminal: "b", Size: 70}}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := c.root
			if !splitPane(&root, "a", c.direction, "n") || !reflect.DeepEqual(root, c.want) {
				t.Fatalf("got %+v", root)
			}
		})
	}
}

func TestUniqueID(t *testing.T) {
	existing := []Terminal{{ID: "my-shell"}, {ID: "my-shell-2"}}
	for in, want := range map[string]string{"My Shell": "my-shell-3", "  Logs / tail ": "logs-tail", "???": "shell", "Ünï": "n"} {
		if got := uniqueID(in, existing); got != want {
			t.Errorf("uniqueID(%q) = %q, want %q", in, got, want)
		}
	}
}
