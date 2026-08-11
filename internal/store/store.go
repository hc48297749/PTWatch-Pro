package store

import (
	"archive/zip"
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"ptwatchpro/internal/model"
)

type Store struct {
	dir    string
	mu     sync.RWMutex
	db     *sql.DB
	dbPath string
}

func New(dir string, databaseDSN ...string) (*Store, error) {
	if dir == "" {
		dir = "./data"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "plugins"), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0700); err != nil {
		return nil, err
	}
	for _, name := range []string{"logs", "exports"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			return nil, err
		}
	}
	dsn := filepath.Join(dir, "ptwatch.db")
	if len(databaseDSN) > 0 && strings.TrimSpace(databaseDSN[0]) != "" {
		dsn = databaseDSN[0]
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{dir: dir, db: db, dbPath: dsn}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.migrateJSONL(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Dir() string                    { return s.dir }
func (s *Store) DBPath() string                 { return s.dbPath }
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{`PRAGMA journal_mode=WAL`, `PRAGMA synchronous=NORMAL`, `PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`,
		`CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY,applied_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS snapshots(id INTEGER PRIMARY KEY AUTOINCREMENT,site_id TEXT NOT NULL,collected_at TEXT NOT NULL,uploaded INTEGER NOT NULL DEFAULT 0,downloaded INTEGER NOT NULL DEFAULT 0,seeding INTEGER NOT NULL DEFAULT 0,seeding_size INTEGER NOT NULL DEFAULT 0,seeding_known INTEGER NOT NULL DEFAULT 0,seeding_size_known INTEGER NOT NULL DEFAULT 0,bonus REAL NOT NULL DEFAULT 0,ratio REAL NOT NULL DEFAULT 0,ratio_inf INTEGER NOT NULL DEFAULT 0,user_level TEXT NOT NULL DEFAULT '',username TEXT NOT NULL DEFAULT '',uid TEXT NOT NULL DEFAULT '',status TEXT NOT NULL DEFAULT 'ok',valid INTEGER NOT NULL DEFAULT 1,error TEXT NOT NULL DEFAULT '',source TEXT NOT NULL DEFAULT 'collector')`,
		`CREATE INDEX IF NOT EXISTS idx_snapshots_site_time ON snapshots(site_id,collected_at)`, `CREATE INDEX IF NOT EXISTS idx_snapshots_time ON snapshots(collected_at)`, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(1,strftime('%Y-%m-%dT%H:%M:%fZ','now'))`}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("database migration: %w", err)
		}
	}
	for _, column := range []struct {
		name string
		sql  string
	}{
		{"seeding_known", `ALTER TABLE snapshots ADD COLUMN seeding_known INTEGER NOT NULL DEFAULT 0`},
		{"seeding_size_known", `ALTER TABLE snapshots ADD COLUMN seeding_size_known INTEGER NOT NULL DEFAULT 0`},
	} {
		has, err := s.hasSnapshotColumn(column.name)
		if err != nil {
			return fmt.Errorf("database migration: %w", err)
		}
		if !has {
			if _, err := s.db.Exec(column.sql); err != nil {
				return fmt.Errorf("database migration: %w", err)
			}
		}
	}
	if _, err := s.db.Exec(`UPDATE snapshots SET seeding_known=1 WHERE seeding > 0 AND seeding_known=0`); err != nil {
		return fmt.Errorf("database migration: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE snapshots SET seeding_size_known=1 WHERE seeding_size > 0 AND seeding_size_known=0`); err != nil {
		return fmt.Errorf("database migration: %w", err)
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(2,strftime('%Y-%m-%dT%H:%M:%fZ','now'))`); err != nil {
		return fmt.Errorf("database migration: %w", err)
	}
	return nil
}

func (s *Store) hasSnapshotColumn(name string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(snapshots)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var columnName, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &columnName, &columnType, &notnull, &defaultValue, &pk); err != nil {
			return false, err
		}
		if columnName == name {
			return true, nil
		}
	}
	return false, rows.Err()
}

func atomicWrite(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) LoadSettings() (model.Settings, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out model.Settings
	b, err := os.ReadFile(filepath.Join(s.dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(b, &out)
	return out, err
}

func (s *Store) SaveSettings(v model.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.dir, "settings.json"), b, 0600)
}

func (s *Store) ListSites() ([]model.Site, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []model.Site
	b, err := os.ReadFile(filepath.Join(s.dir, "sites.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) SaveSites(v []model.Site) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.dir, "sites.json"), b, 0600)
}

func (s *Store) UpsertSite(site model.Site) error {
	sites, err := s.ListSites()
	if err != nil {
		return err
	}
	now := time.Now()
	found := false
	for i := range sites {
		if sites[i].ID == site.ID {
			site.CreatedAt = sites[i].CreatedAt
			site.UpdatedAt = now
			sites[i] = site
			found = true
			break
		}
	}
	if !found {
		if site.CreatedAt.IsZero() {
			site.CreatedAt = now
		}
		site.UpdatedAt = now
		sites = append(sites, site)
	}
	return s.SaveSites(sites)
}

func (s *Store) GetSite(id string) (model.Site, error) {
	sites, err := s.ListSites()
	if err != nil {
		return model.Site{}, err
	}
	for _, x := range sites {
		if x.ID == id {
			return x, nil
		}
	}
	return model.Site{}, os.ErrNotExist
}

func (s *Store) DeleteSite(id string) error {
	sites, err := s.ListSites()
	if err != nil {
		return err
	}
	dst := sites[:0]
	found := false
	for _, x := range sites {
		if x.ID == id {
			found = true
			continue
		}
		dst = append(dst, x)
	}
	if !found {
		return os.ErrNotExist
	}
	return s.SaveSites(dst)
}

func appendJSONLine(path string, v any) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (s *Store) AppendStat(v model.Stat) error {
	return s.AppendSnapshot(model.Snapshot{SiteID: v.SiteID, CollectedAt: v.At, Uploaded: v.Uploaded, Downloaded: v.Downloaded, Seeding: v.Seeding, SeedingSize: v.SeedingSize, SeedingKnown: v.SeedingKnown || v.Seeding > 0, SeedingSizeKnown: v.SeedingSizeKnown || v.SeedingSize > 0, Bonus: v.Bonus, Ratio: v.Ratio, RatioInf: v.RatioInf, UserLevel: v.UserLevel, Username: v.Username, UID: v.UID, Status: "ok", Valid: true, Source: "collector"})
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func (s *Store) AppendSnapshot(v model.Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.CollectedAt.IsZero() {
		v.CollectedAt = time.Now().UTC()
	}
	v.CollectedAt = v.CollectedAt.UTC()
	if v.Status == "" {
		v.Status = "ok"
	}
	if v.Source == "" {
		v.Source = "collector"
	}
	_, err := s.db.Exec(`INSERT INTO snapshots(site_id,collected_at,uploaded,downloaded,seeding,seeding_size,seeding_known,seeding_size_known,bonus,ratio,ratio_inf,user_level,username,uid,status,valid,error,source) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, v.SiteID, v.CollectedAt.Format(time.RFC3339Nano), v.Uploaded, v.Downloaded, v.Seeding, v.SeedingSize, boolInt(v.SeedingKnown), boolInt(v.SeedingSizeKnown), v.Bonus, v.Ratio, boolInt(v.RatioInf), v.UserLevel, v.Username, v.UID, v.Status, boolInt(v.Valid), v.Error, v.Source)
	return err
}

func (s *Store) AppendAlert(v model.Alert) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return appendJSONLine(filepath.Join(s.dir, "alerts.jsonl"), v)
}

func (s *Store) AppendSignin(v model.SigninLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return appendJSONLine(filepath.Join(s.dir, "signin.jsonl"), v)
}

func readJSONLines[T any](path string, max int) ([]T, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var all []T
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 2*1024*1024)
	for sc.Scan() {
		var x T
		if json.Unmarshal(sc.Bytes(), &x) == nil {
			all = append(all, x)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if max > 0 && len(all) > max {
		all = all[len(all)-max:]
	}
	return all, nil
}

func (s *Store) ReadStats(max int) ([]model.Stat, error) {
	q := `SELECT site_id,collected_at,username,uploaded,downloaded,ratio,ratio_inf,bonus,seeding,seeding_size,seeding_known,seeding_size_known,user_level,uid FROM snapshots WHERE valid=1 ORDER BY collected_at`
	var rows *sql.Rows
	var err error
	if max > 0 {
		q = `SELECT site_id,collected_at,username,uploaded,downloaded,ratio,ratio_inf,bonus,seeding,seeding_size,seeding_known,seeding_size_known,user_level,uid FROM (SELECT * FROM snapshots WHERE valid=1 ORDER BY collected_at DESC LIMIT ?) ORDER BY collected_at`
		rows, err = s.db.Query(q, max)
	} else {
		rows, err = s.db.Query(q)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Stat
	for rows.Next() {
		var st model.Stat
		var raw string
		var inf, seedKnown, seedSizeKnown int
		if err := rows.Scan(&st.SiteID, &raw, &st.Username, &st.Uploaded, &st.Downloaded, &st.Ratio, &inf, &st.Bonus, &st.Seeding, &st.SeedingSize, &seedKnown, &seedSizeKnown, &st.UserLevel, &st.UID); err != nil {
			return nil, err
		}
		st.At, _ = time.Parse(time.RFC3339Nano, raw)
		st.RatioInf = inf != 0
		st.SeedingKnown = seedKnown != 0
		st.SeedingSizeKnown = seedSizeKnown != 0
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) QuerySnapshots(siteIDs []string, from, to time.Time, includeInvalid bool) ([]model.Snapshot, error) {
	where := []string{"collected_at >= ?", "collected_at <= ?"}
	args := []any{from.UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano)}
	if !includeInvalid {
		where = append(where, "valid=1")
	}
	if len(siteIDs) > 0 {
		marks := make([]string, len(siteIDs))
		for i, id := range siteIDs {
			marks[i] = "?"
			args = append(args, id)
		}
		where = append(where, "site_id IN ("+strings.Join(marks, ",")+")")
	}
	q := `SELECT id,site_id,collected_at,uploaded,downloaded,seeding,seeding_size,seeding_known,seeding_size_known,bonus,ratio,ratio_inf,user_level,username,uid,status,valid,error,source FROM snapshots WHERE ` + strings.Join(where, " AND ") + ` ORDER BY collected_at`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Snapshot
	for rows.Next() {
		var x model.Snapshot
		var raw string
		var inf, valid, seedKnown, seedSizeKnown int
		if err := rows.Scan(&x.ID, &x.SiteID, &raw, &x.Uploaded, &x.Downloaded, &x.Seeding, &x.SeedingSize, &seedKnown, &seedSizeKnown, &x.Bonus, &x.Ratio, &inf, &x.UserLevel, &x.Username, &x.UID, &x.Status, &valid, &x.Error, &x.Source); err != nil {
			return nil, err
		}
		x.CollectedAt, _ = time.Parse(time.RFC3339Nano, raw)
		x.RatioInf = inf != 0
		x.Valid = valid != 0
		x.SeedingKnown = seedKnown != 0
		x.SeedingSizeKnown = seedSizeKnown != 0
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) LatestSnapshot(siteID string, validOnly bool) (model.Snapshot, bool, error) {
	q := `SELECT id,site_id,collected_at,uploaded,downloaded,seeding,seeding_size,seeding_known,seeding_size_known,bonus,ratio,ratio_inf,user_level,username,uid,status,valid,error,source FROM snapshots WHERE site_id=?`
	if validOnly {
		q += ` AND valid=1`
	}
	q += ` ORDER BY collected_at DESC LIMIT 1`
	var x model.Snapshot
	var raw string
	var inf, valid, seedKnown, seedSizeKnown int
	err := s.db.QueryRow(q, siteID).Scan(&x.ID, &x.SiteID, &raw, &x.Uploaded, &x.Downloaded, &x.Seeding, &x.SeedingSize, &seedKnown, &seedSizeKnown, &x.Bonus, &x.Ratio, &inf, &x.UserLevel, &x.Username, &x.UID, &x.Status, &valid, &x.Error, &x.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return x, false, nil
	}
	if err != nil {
		return x, false, err
	}
	x.CollectedAt, _ = time.Parse(time.RFC3339Nano, raw)
	x.RatioInf = inf != 0
	x.Valid = valid != 0
	x.SeedingKnown = seedKnown != 0
	x.SeedingSizeKnown = seedSizeKnown != 0
	return x, true, nil
}
func (s *Store) CleanupSnapshots(days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM snapshots WHERE collected_at < ?`, time.Now().UTC().Add(-time.Duration(days)*24*time.Hour).Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
func (s *Store) migrateJSONL() error {
	marker := filepath.Join(s.dir, ".history-jsonl-migrated")
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	legacy, err := readJSONLines[model.Stat](filepath.Join(s.dir, "history.jsonl"), 0)
	if err != nil {
		return err
	}
	for _, st := range legacy {
		if err := s.AppendStat(st); err != nil {
			return err
		}
	}
	return os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)), 0600)
}

func (s *Store) ReadAlerts(max int) ([]model.Alert, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return readJSONLines[model.Alert](filepath.Join(s.dir, "alerts.jsonl"), max)
}

func (s *Store) ReadSignin(max int) ([]model.SigninLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return readJSONLines[model.SigninLog](filepath.Join(s.dir, "signin.jsonl"), max)
}

func (s *Store) LatestStats() (map[string]model.Stat, error) {
	stats, err := s.ReadStats(0)
	if err != nil {
		return nil, err
	}
	out := map[string]model.Stat{}
	for _, st := range stats {
		cur, ok := out[st.SiteID]
		if !ok || st.At.After(cur.At) {
			out[st.SiteID] = st
		}
	}
	return out, nil
}

func (s *Store) TodayDeltas(now time.Time) (map[string]model.TrafficDelta, error) {
	stats, err := s.ReadStats(0)
	if err != nil {
		return nil, err
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	type samples struct {
		prior, first, last model.Stat
		hasPrior, hasToday bool
	}
	m := map[string]samples{}
	for _, st := range stats {
		at := st.At.In(now.Location())
		if at.After(now) {
			continue
		}
		p := m[st.SiteID]
		if at.Before(start) {
			if !p.hasPrior || st.At.After(p.prior.At) {
				p.prior = st
				p.hasPrior = true
			}
		} else {
			if !p.hasToday || st.At.Before(p.first.At) {
				p.first = st
			}
			if !p.hasToday || st.At.After(p.last.At) {
				p.last = st
			}
			p.hasToday = true
		}
		m[st.SiteID] = p
	}
	out := map[string]model.TrafficDelta{}
	for id, p := range m {
		if !p.hasToday {
			continue
		}
		base := p.first
		known := p.hasPrior || p.last.At.After(p.first.At)
		if p.hasPrior {
			base = p.prior
		}
		up := p.last.Uploaded - base.Uploaded
		down := p.last.Downloaded - base.Downloaded
		if up < 0 {
			up = 0
		}
		if down < 0 {
			down = 0
		}
		out[id] = model.TrafficDelta{Upload: up, Download: down, Known: known}
	}
	return out, nil
}

func (s *Store) SiteHistory(siteID string, since time.Time) ([]model.Stat, error) {
	stats, err := s.ReadStats(0)
	if err != nil {
		return nil, err
	}
	out := make([]model.Stat, 0)
	for _, st := range stats {
		if st.SiteID == siteID && !st.At.Before(since) {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func (s *Store) LastAlert(siteID, typ string) (model.Alert, bool, error) {
	alerts, err := s.ReadAlerts(0)
	if err != nil {
		return model.Alert{}, false, err
	}
	for i := len(alerts) - 1; i >= 0; i-- {
		if alerts[i].SiteID == siteID && alerts[i].Type == typ {
			return alerts[i], true, nil
		}
	}
	return model.Alert{}, false, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

func (s *Store) Backup() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	dir := filepath.Join(s.dir, "backups", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"config.json", "settings.json", "sites.json", "ptwatch.db", "alerts.jsonl", "signin.jsonl", "secret.key"} {
		src := filepath.Join(s.dir, name)
		if name == "ptwatch.db" {
			src = s.dbPath
		}
		if _, err := os.Stat(src); err == nil {
			if err := copyFile(src, filepath.Join(dir, name)); err != nil {
				return "", fmt.Errorf("backup %s: %w", name, err)
			}
		}
	}
	return dir, nil
}

func (s *Store) BackupArchive() (string, error) {
	dir, err := s.Backup()
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.dir, "backups", "ptwatch-backup-"+time.Now().Format("20060102-150405")+".zip")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			in, e := os.Open(filepath.Join(dir, entry.Name()))
			if e != nil {
				err = e
				break
			}
			out, e := zw.Create(entry.Name())
			if e == nil {
				_, e = io.Copy(out, in)
			}
			_ = in.Close()
			if e != nil {
				err = e
				break
			}
		}
	}
	closeErr := zw.Close()
	fileErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if fileErr != nil {
		return "", fileErr
	}
	return path, nil
}
func safeBackupName(name string) bool {
	if filepath.Base(name) != name || strings.ContainsAny(name, `<>:"/\|?*`) {
		return false
	}
	for _, v := range []string{"config.json", "settings.json", "sites.json", "ptwatch.db", "alerts.jsonl", "signin.jsonl", "secret.key"} {
		if name == v {
			return true
		}
	}
	return false
}
func (s *Store) RestoreArchive(path string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	tmp, err := os.MkdirTemp(s.dir, "restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, f := range zr.File {
		if !safeBackupName(f.Name) {
			return fmt.Errorf("unsafe or unknown backup entry %q", f.Name)
		}
		in, e := f.Open()
		if e != nil {
			return e
		}
		out, e := os.OpenFile(filepath.Join(tmp, f.Name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if e != nil {
			_ = in.Close()
			return e
		}
		_, e = io.Copy(out, in)
		closeErr := out.Close()
		_ = in.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "ptwatch.db")); err != nil {
		return errors.New("backup is missing ptwatch.db")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if err := s.db.Close(); err != nil {
		return err
	}
	for _, f := range zr.File {
		src := filepath.Join(tmp, f.Name)
		dst := filepath.Join(s.dir, f.Name)
		if err := os.Rename(src, dst); err != nil {
			if err := copyFile(src, dst); err != nil {
				return err
			}
		}
	}
	db, err := sql.Open("sqlite", s.dbPath)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	s.db = db
	return s.migrate()
}

func (s *Store) InstallPluginJSON(id string, raw []byte) error {
	if id == "" {
		return errors.New("empty plugin id")
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return errors.New("plugin id can only contain a-z, 0-9, - and _")
		}
	}
	var desc model.PluginDescriptor
	if err := json.Unmarshal(raw, &desc); err != nil {
		return err
	}
	if desc.ID != id {
		return errors.New("plugin id mismatch")
	}
	if desc.Name == "" {
		return errors.New("plugin name required")
	}
	kind := strings.ToLower(strings.TrimSpace(desc.Kind))
	if kind == "" {
		kind = model.PluginKindSite
	}
	if kind != model.PluginKindSite && kind != model.PluginKindGeneral {
		return errors.New("plugin kind must be site or general")
	}
	if kind == model.PluginKindSite {
		auth := strings.ToLower(strings.TrimSpace(desc.AuthMethod))
		if auth == "" {
			auth = model.AuthMethodCookie
		}
		if auth != model.AuthMethodCookie && auth != model.AuthMethodAPIKey {
			return errors.New("site plugin auth_method must be cookie or api_key")
		}
		if auth == model.AuthMethodAPIKey && strings.TrimSpace(desc.Adapter) == "" && desc.ID != "mteam" {
			return errors.New("api_key site plugin requires an adapter")
		}
	}
	path := filepath.Join(s.dir, "plugins", id+".json")
	return atomicWrite(path, raw, 0600)
}
