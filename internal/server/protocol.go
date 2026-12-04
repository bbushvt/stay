package server

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/coder/websocket"
)

// ProtocolVersion is sent in the hello message. See docs/SPEC.md §3.
const ProtocolVersion = 2

// CloseRemoved is the websocket close code sent when a terminal was deleted
// (as opposed to exiting). Mirrored as CLOSE_REMOVED in web/src/protocol.ts.
const CloseRemoved websocket.StatusCode = 4404

// Control messages are JSON objects in websocket text frames.
//
// Server→client binary frames are raw PTY output. Client→server binary frames
// start with a one-byte type so input and image uploads can share a socket:
//
//	0x00 | bytes                         terminal input, written to the PTY
//	0x01 | mimeLen | mime | image bytes  pasted image; mimeLen is one byte (1-255),
//	                                     mime is ASCII such as "image/png"
//
// The server answers an image with a text frame: paste_result{path} or
// paste_error{message}. Frames with an unknown type byte are ignored.
// Mirrored in web/src/protocol.ts.
const (
	frameInput byte = 0x00
	frameImage byte = 0x01
)

// EncodeInput frames terminal input.
func EncodeInput(b []byte) []byte {
	return append([]byte{frameInput}, b...)
}

// EncodeImage frames an image upload.
func EncodeImage(mime string, data []byte) ([]byte, error) {
	if len(mime) == 0 || len(mime) > 255 {
		return nil, errors.New("mime type must be 1-255 bytes")
	}
	out := make([]byte, 0, 2+len(mime)+len(data))
	out = append(out, frameImage, byte(len(mime)))
	out = append(out, mime...)
	return append(out, data...), nil
}

// DecodeFrame splits a client binary frame. For frameInput, mime is empty and
// payload is the input; for frameImage, payload is the image.
func DecodeFrame(frame []byte) (kind byte, mime string, payload []byte, err error) {
	if len(frame) == 0 {
		return 0, "", nil, errors.New("empty frame")
	}
	switch frame[0] {
	case frameInput:
		return frameInput, "", frame[1:], nil
	case frameImage:
		if len(frame) < 2 || frame[1] == 0 || len(frame) < 2+int(frame[1]) {
			return 0, "", nil, errors.New("truncated image frame")
		}
		n := int(frame[1])
		return frameImage, string(frame[2 : 2+n]), frame[2+n:], nil
	}
	return frame[0], "", nil, fmt.Errorf("unknown frame type 0x%02x", frame[0])
}

// ClientMessage is any client→server control message.
type ClientMessage struct {
	Type   string `json:"type"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	Redraw bool   `json:"redraw,omitempty"`
}

type helloMessage struct {
	Type    string `json:"type"` // "hello"
	Version int    `json:"version"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	// PasteMaxBytes is the largest image the server accepts, so clients can refuse early.
	PasteMaxBytes int64 `json:"paste_max_bytes"`
}

type syncMessage struct {
	Type  string `json:"type"`  // "sync"
	State string `json:"state"` // "start" or "end"
}

type exitMessage struct {
	Type string `json:"type"` // "exit"
	Code int    `json:"code"`
}

type pasteResultMessage struct {
	Type string `json:"type"` // "paste_result"
	Path string `json:"path"`
}

type pasteErrorMessage struct {
	Type    string `json:"type"` // "paste_error"
	Message string `json:"message"`
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
