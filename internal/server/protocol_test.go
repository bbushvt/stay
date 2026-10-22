package server

import (
	"bytes"
	"strings"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	img, err := EncodeImage("image/png", []byte{0, 1, 2, 0x89})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		frame   []byte
		kind    byte
		mime    string
		payload []byte
	}{
		{"input", EncodeInput([]byte("ls\r")), frameInput, "", []byte("ls\r")},
		{"input starting with image byte", EncodeInput([]byte{0x01, 'x'}), frameInput, "", []byte{0x01, 'x'}},
		{"empty input", EncodeInput(nil), frameInput, "", []byte{}},
		{"image", img, frameImage, "image/png", []byte{0, 1, 2, 0x89}},
	}
	for _, c := range cases {
		kind, mime, payload, err := DecodeFrame(c.frame)
		if err != nil || kind != c.kind || mime != c.mime || !bytes.Equal(payload, c.payload) {
			t.Errorf("%s: got %d %q %v %v", c.name, kind, mime, payload, err)
		}
	}
}

func TestDecodeFrameErrors(t *testing.T) {
	for name, frame := range map[string][]byte{
		"empty":          {},
		"unknown type":   {0x7f, 'x'},
		"no mime length": {frameImage},
		"zero mime":      {frameImage, 0},
		"short mime":     {frameImage, 9, 'i', 'm'},
	} {
		if _, _, _, err := DecodeFrame(frame); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestEncodeImageMimeLimits(t *testing.T) {
	if _, err := EncodeImage("", nil); err == nil {
		t.Error("empty mime accepted")
	}
	if _, err := EncodeImage(strings.Repeat("a", 256), nil); err == nil {
		t.Error("256-byte mime accepted")
	}
}
