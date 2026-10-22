package paste

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestExtension(t *testing.T) {
	cases := []struct {
		mime, ext string
		err       error
	}{
		{"image/png", "png", nil},
		{"image/jpeg", "jpg", nil},
		{"image/gif", "gif", nil},
		{"image/webp", "webp", nil},
		{"IMAGE/PNG", "png", nil},
		{"image/png; charset=binary", "png", nil},
		{"image/svg+xml", "", ErrUnsupported},
		{"text/plain", "", ErrUnsupported},
		{"", "", ErrUnsupported},
	}
	for _, c := range cases {
		got, err := Extension(c.mime)
		if got != c.ext || !errors.Is(err, c.err) {
			t.Errorf("Extension(%q) = %q, %v; want %q, %v", c.mime, got, err, c.ext, c.err)
		}
	}
}

func TestFilename(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if got, want := Filename(ts, "abc123", "png"), "20260304-050607-abc123.png"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "paste")
	s := &Store{Dir: dir, MaxBytes: 16}
	path, err := s.Save("image/jpeg", []byte("jpegdata"))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(path) || filepath.Dir(path) != dir {
		t.Errorf("path %q not absolute inside %q", path, dir)
	}
	if !regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{6}\.jpg$`).MatchString(filepath.Base(path)) {
		t.Errorf("unexpected file name %q", filepath.Base(path))
	}
	if b, _ := os.ReadFile(path); string(b) != "jpegdata" {
		t.Errorf("content = %q", b)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestSaveTightensExistingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "paste")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Store{Dir: dir, MaxBytes: 16}).Save("image/png", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", fi.Mode().Perm())
	}
}

func TestSaveSizeLimit(t *testing.T) {
	s := &Store{Dir: t.TempDir(), MaxBytes: 4}
	if _, err := s.Save("image/png", make([]byte, 4)); err != nil {
		t.Errorf("exactly at limit: %v", err)
	}
	_, err := s.Save("image/png", make([]byte, 5))
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("over limit: err = %v, want ErrTooLarge", err)
	}
	if _, err := s.Save("image/png", nil); err == nil {
		t.Error("empty image accepted")
	}
	if _, err := s.Save("image/bmp", []byte("x")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("bad type: err = %v", err)
	}
	if es, _ := os.ReadDir(s.Dir); len(es) != 1 {
		t.Errorf("%d files on disk, want only the one accepted image", len(es))
	}
}

func TestCleanup(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	touch := func(name string, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := touch("old.png", 25*time.Hour)
	edge := touch("edge.png", 24*time.Hour) // exactly at retention: kept
	fresh := touch("fresh.png", time.Hour)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(filepath.Join(dir, "sub"), now.Add(-99*time.Hour), now.Add(-99*time.Hour))

	var logged []string
	s := &Store{Dir: dir, Retention: 24 * time.Hour, Now: func() time.Time { return now },
		Debugf: func(f string, a ...any) { logged = append(logged, f) }}
	removed, err := s.Cleanup()
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != old {
		t.Errorf("removed = %v, want [%s]", removed, old)
	}
	for _, p := range []string{edge, fresh, filepath.Join(dir, "sub")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s should remain: %v", p, err)
		}
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "deleted") {
		t.Errorf("debug log = %v", logged)
	}
}

func TestCleanupMissingDir(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "nope"), Retention: time.Hour}
	if removed, err := s.Cleanup(); err != nil || len(removed) != 0 {
		t.Errorf("got %v, %v", removed, err)
	}
}
