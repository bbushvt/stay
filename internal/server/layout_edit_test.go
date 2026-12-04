package server

import (
	"context"
	"time"

	"encoding/json"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bbushvt/stay/internal/config"
)

func postJSON(t *testing.T, url, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func decodeLayout(t *testing.T, res *http.Response) config.Layout {
	t.Helper()
	var l config.Layout
	if err := json.NewDecoder(res.Body).Decode(&l); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestAddTabAndShell(t *testing.T) {
	ts, mgr := newTestServerMgr(t)

	res := postJSON(t, ts.URL+"/api/tabs", `{"title":"Logs","name":"Tail Logs","command":"echo hi"}`, nil)
	if res.StatusCode != 200 {
		t.Fatalf("add tab: %d", res.StatusCode)
	}
	l := decodeLayout(t, res)
	if len(l.Tabs) != 2 || l.Tabs[1].Title != "Logs" || l.Tabs[1].Root.Terminal != "tail-logs" {
		t.Fatalf("layout: %+v", l.Tabs)
	}
	if _, ok := mgr.Get("tail-logs"); !ok {
		t.Fatal("terminal not started")
	}

	res = postJSON(t, ts.URL+"/api/terminals", `{"beside":"main","direction":"horizontal","name":"Tail Logs"}`, nil)
	if res.StatusCode != 200 {
		t.Fatalf("split: %d", res.StatusCode)
	}
	l = decodeLayout(t, res)
	root := l.Tabs[0].Root
	if root.Kind != "split" || root.Direction != "horizontal" || root.Children[1].Terminal != "tail-logs-2" {
		t.Fatalf("root: %+v", root)
	}
}

func TestAddRejects(t *testing.T) {
	ts, mgr := newTestServerMgr(t)
	cases := map[string]struct {
		path, body string
		hdr        map[string]string
		want       int
	}{
		"no title":      {"/api/tabs", `{"name":"x"}`, nil, 400},
		"no name":       {"/api/tabs", `{"title":"x"}`, nil, 400},
		"bad dir":       {"/api/tabs", `{"title":"x","name":"x","dir":"/nonexistent/zzz"}`, nil, 400},
		"bad direction": {"/api/terminals", `{"beside":"main","direction":"diagonal","name":"x"}`, nil, 400},
		"unknown pane":  {"/api/terminals", `{"beside":"nope","direction":"vertical","name":"x"}`, nil, 400},
		"cross origin":  {"/api/tabs", `{"title":"x","name":"x"}`, map[string]string{"Origin": "https://evil.example"}, 403},
		"not json":      {"/api/tabs", `{"title":"x","name":"x"}`, map[string]string{"Content-Type": "text/plain"}, 415},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if res := postJSON(t, ts.URL+c.path, c.body, c.hdr); res.StatusCode != c.want {
				t.Fatalf("got %d, want %d", res.StatusCode, c.want)
			}
		})
	}
	if n := len(mgr.List()); n != 2 {
		t.Fatalf("rejected requests started terminals: %d", n)
	}
}

func TestSaveAndDownload(t *testing.T) {
	ts, _ := newTestServerMgr(t)
	postJSON(t, ts.URL+"/api/terminals", `{"beside":"main","direction":"vertical","name":"Extra","dir":"~"}`, nil)

	res, err := http.Get(ts.URL + "/api/layout.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("headers: %v", res.Header)
	}
	downloaded := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		downloaded.Write(buf[:n])
		if err != nil {
			break
		}
	}
	cfg, err := config.Parse(strings.NewReader(downloaded.String()))
	if err != nil {
		t.Fatalf("downloaded layout does not parse: %v\n%s", err, downloaded)
	}
	if len(cfg.Terminals) != 3 || cfg.Tabs[0].Root.Kind != "split" || cfg.Terminals[2].Dir != "~" {
		t.Fatalf("round trip lost data:\n%s", downloaded)
	}

	var saved struct{ Path string }
	res = postJSON(t, ts.URL+"/api/layout/save", ``, nil)
	if res.StatusCode != 200 {
		t.Fatalf("save: %d", res.StatusCode)
	}
	_ = json.NewDecoder(res.Body).Decode(&saved)
	b, err := os.ReadFile(saved.Path)
	if err != nil || string(b) != downloaded.String() {
		t.Fatalf("saved file differs from download (err %v)", err)
	}
	// A second save keeps the first as a backup.
	postJSON(t, ts.URL+"/api/layout/save", ``, nil)
	if _, err := os.Stat(filepath.Join(filepath.Dir(saved.Path), "layout.yaml.bak")); err != nil {
		t.Fatal(err)
	}
	if res := postJSON(t, ts.URL+"/api/layout/save", ``, map[string]string{"Origin": "https://evil.example"}); res.StatusCode != 403 {
		t.Fatalf("cross-origin save: %d", res.StatusCode)
	}
}

func del(t *testing.T, url string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("DELETE", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestDeleteShell(t *testing.T) {
	ts, mgr := newTestServerMgr(t)
	postJSON(t, ts.URL+"/api/tabs", `{"title":"X","name":"x"}`, nil)
	if _, ok := mgr.Get("x"); !ok {
		t.Fatal("x not started")
	}
	res := del(t, ts.URL+"/api/terminals/x", nil)
	if res.StatusCode != 200 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if l := decodeLayout(t, res); len(l.Tabs) != 1 {
		t.Fatalf("tabs: %+v", l.Tabs)
	}
	if _, ok := mgr.Get("x"); ok {
		t.Fatal("x still present")
	}
}

func TestDeleteTab(t *testing.T) {
	ts, mgr := newTestServerMgr(t)
	postJSON(t, ts.URL+"/api/tabs", `{"title":"X","name":"x"}`, nil)
	postJSON(t, ts.URL+"/api/terminals", `{"beside":"x","direction":"vertical","name":"y"}`, nil)
	res := del(t, ts.URL+"/api/tabs/y", nil)
	if res.StatusCode != 200 {
		t.Fatalf("delete tab: %d", res.StatusCode)
	}
	if l := decodeLayout(t, res); len(l.Tabs) != 1 {
		t.Fatalf("tabs: %+v", l.Tabs)
	}
	for _, id := range []string{"x", "y"} {
		if _, ok := mgr.Get(id); ok {
			t.Fatalf("%s still present", id)
		}
	}
}

func TestDeleteRejects(t *testing.T) {
	ts, mgr := newTestServerMgr(t)
	if res := del(t, ts.URL+"/api/terminals/main", map[string]string{"Origin": "https://evil.example"}); res.StatusCode != 403 {
		t.Fatalf("cross origin: %d", res.StatusCode)
	}
	if res := del(t, ts.URL+"/api/terminals/nope", nil); res.StatusCode != 404 {
		t.Fatalf("unknown: %d", res.StatusCode)
	}
	if res := del(t, ts.URL+"/api/tabs/nope", nil); res.StatusCode != 404 {
		t.Fatalf("unknown tab: %d", res.StatusCode)
	}
	if res := del(t, ts.URL+"/api/terminals/main", nil); res.StatusCode != 409 {
		t.Fatalf("last: %d", res.StatusCode)
	} else if b, _ := io.ReadAll(res.Body); strings.TrimSpace(string(b)) != "cannot delete the last shell" {
		t.Fatalf("last: body %q", b)
	}
	if res := del(t, ts.URL+"/api/tabs/main", nil); res.StatusCode != 409 {
		t.Fatalf("last tab: %d", res.StatusCode)
	}
	if _, ok := mgr.Get("main"); !ok {
		t.Fatal("main removed")
	}
	postJSON(t, ts.URL+"/api/tabs", `{"title":"X","name":"x"}`, nil)
	if res := del(t, ts.URL+"/api/terminals/x", nil); res.StatusCode != 200 {
		t.Fatalf("first delete: %d", res.StatusCode)
	}
	if res := del(t, ts.URL+"/api/terminals/x", nil); res.StatusCode != 404 {
		t.Fatalf("second delete: %d", res.StatusCode)
	}
}

func TestDeleteClosesWebsocket(t *testing.T) {
	ts, _ := newTestServerMgr(t)
	postJSON(t, ts.URL+"/api/tabs", `{"title":"X","name":"x"}`, nil)
	c := dial(t, ts, "x")
	collectUntilSyncEnd(t, c)
	if res := del(t, ts.URL+"/api/terminals/x", nil); res.StatusCode != 200 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		if got := websocket.CloseStatus(err); got != 4404 {
			t.Fatalf("close status %d (%v), want 4404", got, err)
		}
		return
	}
}

// A window that reconnects after another one deleted the shell must learn it
// was removed, not retry forever.
func TestDialDeletedTerminalClosesRemoved(t *testing.T) {
	ts, _ := newTestServerMgr(t)
	postJSON(t, ts.URL+"/api/tabs", `{"title":"X","name":"x"}`, nil)
	if res := del(t, ts.URL+"/api/terminals/x", nil); res.StatusCode != 200 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	c := dial(t, ts, "x")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := c.Read(ctx)
	if got := websocket.CloseStatus(err); got != 4404 {
		t.Fatalf("close status %d (%v), want 4404", got, err)
	}
}
