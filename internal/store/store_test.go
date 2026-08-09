package store

import (
	"path/filepath"
	"testing"
	"time"

	"ptwatchpro/internal/model"
)

func TestSnapshotRoundTripAndCleanup(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	good := model.Snapshot{SiteID: "alpha", CollectedAt: now, Uploaded: 100, Downloaded: 20, Seeding: 3, SeedingSize: 4096, Bonus: 8.5, Ratio: 5, UserLevel: "Power User", Status: "ok", Valid: true}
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
	if err != nil || !ok || latest.SeedingSize != 4096 {
		t.Fatalf("latest=%#v ok=%v err=%v", latest, ok, err)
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
