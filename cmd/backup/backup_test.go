package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var night = time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)

// newSourceDB makes a small reading database in WAL mode (like the API's)
// with two books.
func newSourceDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "reading.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE books (book_id INTEGER PRIMARY KEY, title TEXT NOT NULL);
		INSERT INTO books (title) VALUES ('Dune'), ('Emma');`)
	if err != nil {
		t.Fatalf("seed source: %v", err)
	}
	return db
}

func titles(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT title FROM books ORDER BY book_id")
	if err != nil {
		t.Fatalf("query backup %s: %v", path, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// touch creates an empty file.
func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, ",")
}

// --- backupDB ---

func TestBackupDB(t *testing.T) {
	db := newSourceDB(t)
	dir := filepath.Join(t.TempDir(), "backups") // doesn't exist yet: backupDB creates it

	path, err := backupDB(context.Background(), db, dir, night)
	if err != nil {
		t.Fatalf("backupDB: %v", err)
	}
	if want := filepath.Join(dir, "reading-2026-12-23T030000Z.db"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	if got := titles(t, path); got != "Dune,Emma" {
		t.Errorf("backup has books %q, want Dune,Emma", got)
	}
}

// The name uses UTC, whatever time zone the Mac is in, so names sort by time.
func TestBackupDBNameIsUTC(t *testing.T) {
	db := newSourceDB(t)
	dir := t.TempDir()
	sgt := time.FixedZone("UTC+8", 8*60*60)
	path, err := backupDB(context.Background(), db, dir, time.Date(2026, 12, 23, 11, 0, 0, 0, sgt))
	if err != nil {
		t.Fatalf("backupDB: %v", err)
	}
	if want := filepath.Join(dir, "reading-2026-12-23T030000Z.db"); path != want {
		t.Errorf("path = %q, want %q (11:00 at UTC+8 is 03:00 UTC)", path, want)
	}
}

// Rows written a moment ago may still sit in reading.db-wal, not in
// reading.db itself. Copying the file would miss them; VACUUM INTO
// reads through SQLite and gets everything committed.
func TestBackupDBIncludesWALData(t *testing.T) {
	db := newSourceDB(t)
	if _, err := db.Exec(`INSERT INTO books (title) VALUES ('Ulysses')`); err != nil {
		t.Fatal(err)
	}
	path, err := backupDB(context.Background(), db, t.TempDir(), night)
	if err != nil {
		t.Fatalf("backupDB: %v", err)
	}
	if got := titles(t, path); got != "Dune,Emma,Ulysses" {
		t.Errorf("backup has books %q, want Dune,Emma,Ulysses", got)
	}
}

// Same timestamp twice: the second call must fail, not overwrite or
// damage the first backup.
func TestBackupDBExistingFileIsAnError(t *testing.T) {
	db := newSourceDB(t)
	dir := t.TempDir()
	first, err := backupDB(context.Background(), db, dir, night)
	if err != nil {
		t.Fatalf("first backupDB: %v", err)
	}
	db.Exec(`INSERT INTO books (title) VALUES ('Changed')`)
	if _, err := backupDB(context.Background(), db, dir, night); err == nil {
		t.Fatal("second backupDB with the same time returned nil, want an error")
	}
	if got := titles(t, first); got != "Dune,Emma" {
		t.Errorf("first backup now has %q, want it untouched (Dune,Emma)", got)
	}
}

// The path goes into SQL. A quote in a folder name must not break it.
func TestBackupDBPathWithQuote(t *testing.T) {
	db := newSourceDB(t)
	dir := filepath.Join(t.TempDir(), "Rubz's backups")
	path, err := backupDB(context.Background(), db, dir, night)
	if err != nil {
		t.Fatalf("backupDB into %q: %v (pass the path as a ? parameter)", dir, err)
	}
	if got := titles(t, path); got != "Dune,Emma" {
		t.Errorf("backup has books %q", got)
	}
}

// --- pruneBackups ---

func TestPruneBackupsKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	for _, day := range []string{"19", "23", "20", "22", "21"} { // created out of order on purpose
		touch(t, filepath.Join(dir, "reading-2026-12-"+day+"T030000Z.db"))
	}
	touch(t, filepath.Join(dir, "notes.txt"))   // not a backup: never touched
	touch(t, filepath.Join(dir, "pets-old.db")) // not ours either

	if err := pruneBackups(dir, 3); err != nil {
		t.Fatalf("pruneBackups: %v", err)
	}
	want := "notes.txt,pets-old.db,reading-2026-12-21T030000Z.db,reading-2026-12-22T030000Z.db,reading-2026-12-23T030000Z.db"
	if got := names(t, dir); got != want {
		t.Errorf("files left:\n got: %s\nwant: %s", got, want)
	}
}

func TestPruneBackupsFewerThanKeep(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "reading-2026-12-22T030000Z.db"))
	touch(t, filepath.Join(dir, "reading-2026-12-23T030000Z.db"))
	if err := pruneBackups(dir, 7); err != nil {
		t.Fatalf("pruneBackups: %v", err)
	}
	if got := names(t, dir); got != "reading-2026-12-22T030000Z.db,reading-2026-12-23T030000Z.db" {
		t.Errorf("files left: %s, want both", got)
	}
}

// keep 0 would delete every backup, including the one just made.
func TestPruneBackupsRejectsKeepBelowOne(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "reading-2026-12-23T030000Z.db"))
	for _, keep := range []int{0, -1} {
		if err := pruneBackups(dir, keep); err == nil {
			t.Errorf("pruneBackups(keep=%d) returned nil, want an error", keep)
		}
	}
	if got := names(t, dir); got != "reading-2026-12-23T030000Z.db" {
		t.Errorf("files left: %q, want the backup untouched", got)
	}
}

// --- loadConfig ---

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr bool
	}{
		{"defaults", nil, config{DBPath: "reading.db", BackupDir: "backups", Keep: 7}, false},
		{"from env", map[string]string{"DB_PATH": "/tmp/r.db", "BACKUP_DIR": "/tmp/b", "BACKUP_KEEP": "3"},
			config{DBPath: "/tmp/r.db", BackupDir: "/tmp/b", Keep: 3}, false},
		{"keep not a number", map[string]string{"BACKUP_KEEP": "lots"}, config{}, true},
		{"keep zero", map[string]string{"BACKUP_KEEP": "0"}, config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{"DB_PATH", "BACKUP_DIR", "BACKUP_KEEP"} {
				t.Setenv(k, tt.env[k]) // "" when not set in this case
			}
			got, err := loadConfig()
			if tt.wantErr {
				if err == nil {
					t.Errorf("loadConfig() = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if got != tt.want {
				t.Errorf("loadConfig() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
