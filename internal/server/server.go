// Package server serves the embedded frontend and the per-terminal websocket.
// It performs no authentication; see docs/SPEC.md §7.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/bbushvt/stay/internal/config"
	"github.com/bbushvt/stay/internal/paste"
	"github.com/bbushvt/stay/internal/terminal"
)

const (
	maxMessageBytes = 1 << 20
	writeTimeout    = 10 * time.Second
	pingInterval    = 30 * time.Second
	maxDim          = 1000
	replayChunk     = 64 << 10
)

// Server routes HTTP requests to sessions and static assets.
type Server struct {
	terms   *terminal.Manager
	pastes  *paste.Store
	live    *config.Live
	assets  fs.FS
	version string
}

// New builds a Server. assets is the frontend root (index.html at its top level);
// version is the daemon's release version, shown in the UI's About dialog.
// pastes receives images pasted into terminals.
func New(terms *terminal.Manager, live *config.Live, assets fs.FS, version string, pastes *paste.Store) *Server {
	return &Server{terms: terms, pastes: pastes, live: live, assets: assets, version: version}
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/layout", s.handleLayout)
	mux.HandleFunc("GET /api/layout.yaml", s.handleDownload)
	mux.HandleFunc("POST /api/layout/save", s.handleSave)
	mux.HandleFunc("POST /api/tabs", s.handleAddTab)
	mux.HandleFunc("POST /api/terminals", s.handleAddTerminal)
	mux.HandleFunc("DELETE /api/terminals/{id}", s.handleDeleteTerminal)
	mux.HandleFunc("DELETE /api/tabs/{terminal}", s.handleDeleteTab)
	mux.HandleFunc("GET /api/terminals", s.handleList)
	mux.HandleFunc("POST /api/terminals/{id}/restart", s.handleRestart)
	mux.HandleFunc("GET /ws/terminals/{id}", s.handleTerminal)
	mux.Handle("GET /", http.FileServerFS(s.assets))
	return mux
}

func (s *Server) handleLayout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		config.Layout
		Version string `json:"version"`
	}{s.live.Layout(), s.version})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	b, err := s.live.YAML()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="layout.yaml"`)
	_, _ = w.Write(b)
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(w, r) {
		return
	}
	path, err := s.live.Save()
	if err != nil {
		log.Printf("save layout: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("layout saved to %s", path)
	writeJSON(w, struct {
		Path string `json:"path"`
	}{path})
}

// shellRequest is the body of the add-tab and add-shell requests.
type shellRequest struct {
	Title     string `json:"title"`     // add tab: the tab's title
	Beside    string `json:"beside"`    // add shell: terminal id of the pane to split
	Direction string `json:"direction"` // add shell: horizontal (to the right) or vertical (below)
	Name      string `json:"name"`
	Dir       string `json:"dir"`
	Command   string `json:"command"`
}

func (s *Server) handleAddTab(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeShellRequest(w, r)
	if !ok {
		return
	}
	layout, err := s.live.AddTab(req.Title, config.NewTerminal{Name: req.Name, Dir: req.Dir, Command: req.Command})
	s.replyLayout(w, layout, err)
}

func (s *Server) handleAddTerminal(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeShellRequest(w, r)
	if !ok {
		return
	}
	layout, err := s.live.Split(req.Beside, req.Direction, config.NewTerminal{Name: req.Name, Dir: req.Dir, Command: req.Command})
	s.replyLayout(w, layout, err)
}

func (s *Server) handleDeleteTerminal(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(w, r) {
		return
	}
	layout, err := s.live.RemoveTerminal(r.PathValue("id"))
	s.replyLayout(w, layout, err)
}

func (s *Server) handleDeleteTab(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(w, r) {
		return
	}
	layout, err := s.live.RemoveTab(r.PathValue("terminal"))
	s.replyLayout(w, layout, err)
}

func (s *Server) replyLayout(w http.ResponseWriter, layout config.Layout, err error) {
	switch {
	case err == nil:
		writeJSON(w, struct {
			config.Layout
			Version string `json:"version"`
		}{layout, s.version})
	case errors.Is(err, config.ErrInvalid):
		http.Error(w, strings.TrimPrefix(err.Error(), config.ErrInvalid.Error()+": "), http.StatusBadRequest)
	case errors.Is(err, config.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, config.ErrLast):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		log.Printf("edit layout: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// decodeShellRequest checks the request is same-origin JSON. Requiring a JSON
// content type also rules out cross-site <form> posts; these requests start
// processes, so they get both defences.
func decodeShellRequest(w http.ResponseWriter, r *http.Request) (shellRequest, bool) {
	var req shellRequest
	if !sameOrigin(w, r) {
		return req, false
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return req, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "bad request body", http.StatusBadRequest)
		return req, false
	}
	return req, true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// sameOrigin refuses requests whose Origin header names another host (browsers
// attach Origin to POSTs, so this blocks cross-site request forgery).
func sameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, r.Host) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return false
		}
	}
	return true
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.terms.List())
}

// handleRestart respawns an exited terminal. Browsers attach an Origin header
// to POSTs, so the same-origin check blocks cross-site request forgery.
func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(w, r) {
		return
	}
	err := s.terms.Restart(r.PathValue("id"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, terminal.ErrRunning):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusNotFound)
	}
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, ok := s.terms.Get(id)

	// Default AcceptOptions enforce same-origin (Origin host == Host), which is
	// our protection against cross-site websocket hijacking.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already replied
	}
	defer c.CloseNow()
	if !ok {
		// Unknown or deleted: say so with a close code. A plain HTTP 404 reaches
		// the browser only as 1006, which the client would retry forever.
		c.Close(CloseRemoved, "removed")
		return
	}
	// Room for the largest image plus its frame header.
	c.SetReadLimit(max(maxMessageBytes, s.pastes.MaxBytes+1<<10))

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	history, sub := sess.Attach()
	defer sub.Close()

	if err := write(ctx, c, websocket.MessageText, mustJSON(helloMessage{
		Type: "hello", Version: ProtocolVersion, ID: id, Name: sess.Name, PasteMaxBytes: s.pastes.MaxBytes,
	})); err != nil {
		return
	}

	// Replay: bracketed by sync messages so the client can reset first and
	// knows when live output begins (SPEC §5).
	if err := write(ctx, c, websocket.MessageText, mustJSON(syncMessage{Type: "sync", State: "start"})); err != nil {
		return
	}
	for len(history) > 0 {
		n := min(len(history), replayChunk)
		if err := write(ctx, c, websocket.MessageBinary, history[:n]); err != nil {
			return
		}
		history = history[n:]
	}
	if err := write(ctx, c, websocket.MessageText, mustJSON(syncMessage{Type: "sync", State: "end"})); err != nil {
		return
	}

	go func() {
		defer cancel()
		s.readLoop(ctx, c, sess)
	}()

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case data, ok := <-sub.C:
			if !ok {
				s.finish(ctx, c, id, sess)
				return
			}
			if err := write(ctx, c, websocket.MessageBinary, data); err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, writeTimeout)
			err := c.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		}
	}
}

// finish handles the subscriber channel closing: the shell was removed, the
// shell exited (tell the client), or this client was too slow and was dropped.
func (s *Server) finish(ctx context.Context, c *websocket.Conn, id string, sess *terminal.Session) {
	if _, ok := s.terms.Get(id); !ok {
		c.Close(CloseRemoved, "removed")
		return
	}
	select {
	case <-sess.Done():
		_ = write(ctx, c, websocket.MessageText, mustJSON(exitMessage{Type: "exit", Code: sess.ExitCode()}))
		c.Close(websocket.StatusNormalClosure, "exited")
	default:
		c.Close(websocket.StatusPolicyViolation, "client too slow")
	}
}

func (s *Server) readLoop(ctx context.Context, c *websocket.Conn, sess *terminal.Session) {
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		switch typ {
		case websocket.MessageBinary:
			kind, mime, payload, err := DecodeFrame(data)
			if err != nil {
				continue
			}
			switch kind {
			case frameInput:
				if _, err := sess.Write(payload); err != nil {
					return
				}
			case frameImage:
				var reply any
				if path, err := s.pastes.Save(mime, payload); err != nil {
					log.Printf("paste %q: %v", sess.Name, err)
					reply = pasteErrorMessage{Type: "paste_error", Message: err.Error()}
				} else {
					reply = pasteResultMessage{Type: "paste_result", Path: path}
				}
				if err := write(ctx, c, websocket.MessageText, mustJSON(reply)); err != nil {
					return
				}
			}
		case websocket.MessageText:
			var m ClientMessage
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if m.Type == "resize" && m.Cols > 0 && m.Rows > 0 && m.Cols <= maxDim && m.Rows <= maxDim {
				apply := sess.Resize
				if m.Redraw {
					apply = sess.Redraw
				}
				if err := apply(uint16(m.Cols), uint16(m.Rows)); err != nil {
					log.Printf("resize %q: %v", sess.Name, err)
				}
			}
		}
	}
}

func write(ctx context.Context, c *websocket.Conn, typ websocket.MessageType, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.Write(ctx, typ, data)
}
