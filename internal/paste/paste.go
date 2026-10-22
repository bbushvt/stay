// Package paste stores images pasted into the browser so that programs in the
// workspace (notably Claude Code) can read them by path. See docs/SPEC.md §3.
package paste

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultMaxBytes  = 20 << 20
	DefaultRetention = 24 * time.Hour
	cleanupInterval  = time.Hour
)

var (
	ErrTooLarge    = errors.New("image is too large")
	ErrUnsupported = errors.New("unsupported image type")
)

var extensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// Extension maps a MIME type (parameters and case ignored) to a file extension.
func Extension(mimeType string) (string, error) {
	base, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		base = strings.ToLower(strings.TrimSpace(mimeType))
	}
	if ext, ok := extensions[base]; ok {
		return ext, nil
	}
	return "", fmt.Errorf("%w: %q", ErrUnsupported, mimeType)
}

// Filename builds YYYYMMDD-HHMMSS-<suffix>.<ext> for time t.
func Filename(t time.Time, suffix, ext string) string {
	return t.Format("20060102-150405") + "-" + suffix + "." + ext
}

// Store writes pasted images into Dir and expires old ones.
type Store struct {
	Dir       string
	MaxBytes  int64
	Retention time.Duration
	// Debugf, if set, receives debug-level messages (what cleanup deleted).
	Debugf func(format string, args ...any)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// DefaultDir is ~/.stay/paste.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".stay", "paste"), nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) debugf(format string, args ...any) {
	if s.Debugf != nil {
		s.Debugf(format, args...)
	}
}

// Save validates and writes one image, returning its absolute path.
func (s *Store) Save(mimeType string, data []byte) (string, error) {
	ext, err := Extension(mimeType)
	if err != nil {
		return "", err
	}
	if int64(len(data)) > s.MaxBytes {
		return "", fmt.Errorf("%w (limit %d MB)", ErrTooLarge, s.MaxBytes>>20)
	}
	if len(data) == 0 {
		return "", errors.New("image is empty")
	}
	dir, err := filepath.Abs(s.Dir)
	if err != nil {
		return "", err
	}
	// MkdirAll leaves an existing directory's mode alone; tighten it ourselves.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	for range 5 {
		var rnd [3]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", err
		}
		path := filepath.Join(dir, Filename(s.now(), hex.EncodeToString(rnd[:]), ext))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			os.Remove(path)
			return "", err
		}
		if err := f.Close(); err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", errors.New("could not pick an unused file name")
}

// Cleanup deletes regular files in Dir last modified more than Retention ago
// and returns the paths removed. A missing directory is not an error.
func (s *Store) Cleanup() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cutoff := s.now().Add(-s.Retention)
	var removed []string
	var errs []error
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(s.Dir, e.Name())
		if err := os.Remove(path); err != nil {
			errs = append(errs, err)
			continue
		}
		s.debugf("paste: deleted %s (modified %s)", path, info.ModTime().Format(time.RFC3339))
		removed = append(removed, path)
	}
	return removed, errors.Join(errs...)
}

// Run cleans up immediately and then hourly until ctx ends. Errors are reported
// through errf (nil to ignore).
func (s *Store) Run(ctx context.Context, errf func(error)) {
	tick := time.NewTicker(cleanupInterval)
	defer tick.Stop()
	for {
		if _, err := s.Cleanup(); err != nil && errf != nil {
			errf(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
