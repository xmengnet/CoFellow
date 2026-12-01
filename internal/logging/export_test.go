package logging

import (
	"archive/zip"
	"io"
	"path/filepath"
	"testing"
	"time"
)

func TestExportTo_WritesZipOfDailyFiles(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)}
	closeFn := Init(Options{Dir: dir, Now: clock.Now})
	defer closeFn()

	l := New("test")
	l.Info("day.one", "first day", Fields{})
	clock.Advance(24 * time.Hour)
	l.Info("day.two", "second day", Fields{})

	dest := t.TempDir()
	path, err := ExportTo(dest)
	if err != nil {
		t.Fatalf("ExportTo: %v", err)
	}
	if filepath.Dir(path) != dest {
		t.Fatalf("zip path = %s, want under %s", path, dest)
	}

	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Fatalf("zip entries = %d, want 2", len(zr.File))
	}

	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		if len(data) == 0 {
			t.Fatalf("entry %s is empty", f.Name)
		}
	}
	for _, name := range []string{"cofellow-2026-11-29.jsonl", "cofellow-2026-11-30.jsonl"} {
		if !seen[name] {
			t.Fatalf("missing zip entry %s (got %v)", name, seen)
		}
	}
}

func TestExportTo_NoLogsReturnsError(t *testing.T) {
	dir := t.TempDir()
	closeFn := Init(Options{Dir: dir, Now: func() time.Time {
		return time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	}})
	defer closeFn()

	if _, err := ExportTo(t.TempDir()); err == nil {
		t.Fatal("export of an empty log dir should fail")
	}
}
