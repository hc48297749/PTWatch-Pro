package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"ptwatchpro/internal/model"
)

func TestMigrationAddsSeedingValidityColumns(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE snapshots(id INTEGER PRIMARY KEY AUTOINCREMENT,site_id TEXT NOT NULL,collected_at TEXT NOT NULL,uploaded INTEGER NOT NULL DEFAULT 0,downloaded INTEGER NOT NULL DEFAULT 0,seeding INTEGER NOT NULL DEFAULT 0,seeding_size INTEGER NOT NULL DEFAULT 0,bonus REAL NOT NULL DEFAULT 0,ratio REAL NOT NULL DEFAULT 0,ratio_inf INTEGER NOT NULL DEFAULT 0,user_level TEXT NOT NULL DEFAULT '',username TEXT NOT NULL DEFAULT '',uid TEXT NOT NULL DEFAULT '',status TEXT NOT NULL DEFAULT 'ok',valid INTEGER NOT NULL DEFAULT 1,error TEXT NOT NULL DEFAULT '',source TEXT NOT NULL DEFAULT 'collector')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO snapshots(site_id,collected_at,seeding,seeding_size,status,valid) VALUES(?,?,?,?,?,?)`, "legacy", time.Now().UTC().Format(time.RFC3339Nano), 4, 4096, "ok", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := New(dir, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	latest, ok, err := s.LatestSnapshot("legacy", true)
	if err != nil || !ok || !latest.SeedingKnown || !latest.SeedingSizeKnown {
		t.Fatalf("legacy snapshot migration failed: %#v ok=%v err=%v", latest, ok, err)
	}
}

func TestSnapshotRoundTripAndCleanup(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	good := model.Snapshot{SiteID: "alpha", CollectedAt: now, Uploaded: 100, Downloaded: 20, Seeding: 3, SeedingSize: 4096, SeedingKnown: true, SeedingSizeKnown: true, Bonus: 8.5, Ratio: 5, UserLevel: "Power User", Status: "ok", Valid: true}
	if err := s.AppendSnapshot(good); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendSnapshot(model.Snapshot{SiteID: "alpha", CollectedAt: now.Add(time.Minute), Status: "error", Valid: false, Error: "parse"}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.QuerySnapshots([]string{"alpha"}, now.Add(-time.Hour), now.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || !rows[0].Valid || rows[1].Valid {
		t.Fatalf("unexpected rows: %#v", rows)
	}
	latest, ok, err := s.LatestSnapshot("alpha", true)
	if err != nil || !ok || latest.SeedingSize != 4096 || !latest.SeedingKnown || !latest.SeedingSizeKnown {
		t.Fatalf("latest=%#v ok=%v err=%v", latest, ok, err)
	}
}

func TestTodayDeltasUsePreviousDayBaseline(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 8, 10, 10, 0, 0, 0, loc)
	appendStat := func(site string, at time.Time, up, down int64, valid bool) {
		t.Helper()
		if err := s.AppendSnapshot(model.Snapshot{SiteID: site, CollectedAt: at, Uploaded: up, Downloaded: down, Status: "ok", Valid: valid}); err != nil {
			t.Fatal(err)
		}
	}
	appendStat("with-prior", time.Date(2026, 8, 9, 23, 50, 0, 0, loc), 100, 50, true)
	appendStat("with-prior", time.Date(2026, 8, 10, 9, 0, 0, 0, loc), 160, 70, true)
	appendStat("two-today", time.Date(2026, 8, 10, 8, 0, 0, 0, loc), 200, 80, true)
	appendStat("two-today", time.Date(2026, 8, 10, 9, 0, 0, 0, loc), 230, 90, true)
	appendStat("one-only", time.Date(2026, 8, 10, 9, 0, 0, 0, loc), 500, 100, true)
	appendStat("with-prior", time.Date(2026, 8, 10, 9, 30, 0, 0, loc), 999, 999, false)

	deltas, err := s.TodayDeltas(now)
	if err != nil {
		t.Fatal(err)
	}
	if got := deltas["with-prior"]; !got.Known || got.Upload != 60 || got.Download != 20 {
		t.Fatalf("previous-day baseline delta = %#v", got)
	}
	if got := deltas["two-today"]; !got.Known || got.Upload != 30 || got.Download != 10 {
		t.Fatalf("same-day baseline delta = %#v", got)
	}
	if got := deltas["one-only"]; got.Known || got.Upload != 0 || got.Download != 0 {
		t.Fatalf("single sample must be unknown, got %#v", got)
	}
}
func TestBackupArchive(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AppendSnapshot(model.Snapshot{SiteID: "x", CollectedAt: time.Now(), Status: "ok", Valid: true}); err != nil {
		t.Fatal(err)
	}
	path, err := s.BackupArchive()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".zip" {
		t.Fatalf("unexpected backup %s", path)
	}
}
