package server

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bbushvt/stay/internal/paste"
)

// readPasteReply returns the next paste_result or paste_error message.
func readPasteReply(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var m map[string]any
		if json.Unmarshal(data, &m) == nil && strings.HasPrefix(m["type"].(string), "paste_") {
			return m
		}
	}
}

func TestPasteImageOverWebsocket(t *testing.T) {
	dir := t.TempDir()
	ts, _ := newTestServerPaste(t, &paste.Store{Dir: dir, MaxBytes: 1 << 10})
	c := dial(t, ts, "main")
	ctx := context.Background()

	frame, _ := EncodeImage("image/png", []byte("\x89PNGfake"))
	c.Write(ctx, websocket.MessageBinary, frame)
	m := readPasteReply(t, c)
	path, _ := m["path"].(string)
	if m["type"] != "paste_result" || !strings.HasPrefix(path, dir+"/") || !strings.HasSuffix(path, ".png") {
		t.Fatalf("reply = %v", m)
	}
	if b, _ := os.ReadFile(path); string(b) != "\x89PNGfake" {
		t.Errorf("stored %q", b)
	}

	// Too large: an error reply, the connection survives, and terminal input still works.
	big, _ := EncodeImage("image/png", make([]byte, 2<<10))
	c.Write(ctx, websocket.MessageBinary, big)
	if m := readPasteReply(t, c); m["type"] != "paste_error" || !strings.Contains(m["message"].(string), "too large") {
		t.Fatalf("reply = %v", m)
	}
	c.Write(ctx, websocket.MessageBinary, EncodeInput([]byte("echo still-$((1+1))\n")))
	readUntil(t, c, "still-2")

	// Unsupported type.
	bad, _ := EncodeImage("application/pdf", []byte("x"))
	c.Write(ctx, websocket.MessageBinary, bad)
	if m := readPasteReply(t, c); m["type"] != "paste_error" {
		t.Fatalf("reply = %v", m)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("%d files stored, want 1", len(es))
	}
}
