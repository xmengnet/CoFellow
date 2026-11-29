package sqliteutil

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestDSNCarriesEveryPragma 防止连接串被改回「缺 autocheckpoint」的旧形态。
//
// 背景：2026-11-27 实测 WAL 涨到 3.6GB 导致关窗卡死，根因之一就是连接串
// 没有显式 wal_autocheckpoint，且退出时不 checkpoint。
func TestDSNCarriesEveryPragma(t *testing.T) {
	dsn := DSN("/tmp/x.db")
	for _, want := range []string{
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"foreign_keys(ON)",
		"wal_autocheckpoint(",
	} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("DSN missing %q:\n%s", want, dsn)
		}
	}
}

// TestDSNEscapesWindowsPath 确认路径里的反斜杠被转成斜杠，不会破坏 DSN。
func TestDSNEscapesWindowsPath(t *testing.T) {
	if got := DSN(`C:\Users\x\db.sqlite`); strings.Contains(got, `\`) {
		t.Fatalf("DSN keeps backslashes: %s", got)
	}
}

// TestCheckpointTruncatesWAL 确认 Checkpoint 真的把 WAL 截到 0。
//
// 用 TRUNCATE 而不是 PASSIVE/RESTART 的原因就在这个断言里：后者只把内容
// 合并回主库，文件大小不变，对已经膨胀的存量 WAL 等于没修。
func TestCheckpointTruncatesWAL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE t(x)"); err != nil {
		t.Fatalf("create: %v", err)
	}
	for i := 0; i < 200; i++ {
		if _, err := db.Exec("INSERT INTO t VALUES (?)", i); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("expected a non-empty WAL before checkpoint (err=%v)", err)
	}

	if err := Checkpoint(db); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		t.Fatalf("WAL not truncated: %d bytes", fi.Size())
	}

	var n int
	if err := db.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 200 {
		t.Fatalf("rows after checkpoint = %d, want 200", n)
	}
}

// TestCheckpointNilIsNoop 让退出路径可以无条件调用它。
func TestCheckpointNilIsNoop(t *testing.T) {
	if err := Checkpoint(nil); err != nil {
		t.Fatalf("nil checkpoint: %v", err)
	}
}
