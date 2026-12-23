package main

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// --- helpers ---

// openPlain opens a SQLite file with no migrations run, so tests can set
// up "old" databases by hand.
func openPlain(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	return v
}

// columns returns the column names of a table ("" joined by ",").
func columns(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	rows, err := db.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		rows.Scan(&c)
		cols = append(cols, c)
	}
	return strings.Join(cols, ",")
}

// latestVersion is the highest number among the real embedded migrations.
func latestVersion(t *testing.T) int {
	t.Helper()
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	latest := 0
	for _, e := range entries {
		num, _, _ := strings.Cut(e.Name(), "_")
		n, err := strconv.Atoi(num)
		if err != nil {
			t.Fatalf("embedded migration %q has no number prefix", e.Name())
		}
		latest = max(latest, n)
	}
	return latest
}

// --- the real migrations ---

func TestMigrationFiles(t *testing.T) {
	for _, name := range []string{"0001_init.sql", "0002_session_source.sql"} {
		if _, err := fs.Stat(migrationFiles, "migrations/"+name); err != nil {
			t.Errorf("embedded migrations should contain %s: %v", name, err)
		}
	}
}

func TestMigrateFreshDB(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	if got, want := userVersion(t, db), latestVersion(t); got != want {
		t.Errorf("user_version = %d, want %d (the latest migration)", got, want)
	}
	if cols := columns(t, db, "books"); !strings.Contains(cols, "total_pages") {
		t.Errorf("books columns = %q, want the 0001 schema", cols)
	}
	if cols := columns(t, db, "reading_sessions"); !strings.HasSuffix(cols, ",source") {
		t.Errorf("reading_sessions columns = %q, want source added by 0002", cols)
	}
}

// Starting the API twice on the same file must not re-run anything.
func TestMigrateTwiceIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twice.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("first openDB: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO books (title, author, total_pages) VALUES ('Dune', 'Frank Herbert', 412)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	db.Close()

	db, err = openDB(path) // 0002 is an ALTER TABLE: running it again would fail with "duplicate column"
	if err != nil {
		t.Fatalf("second openDB: %v", err)
	}
	defer db.Close()
	if err := migrate(context.Background(), db, migrationFiles); err != nil {
		t.Fatalf("third migrate: %v", err)
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM books").Scan(&n)
	if n != 1 {
		t.Errorf("books = %d rows, want 1", n)
	}
	if got, want := userVersion(t, db), latestVersion(t); got != want {
		t.Errorf("user_version = %d, want %d", got, want)
	}
}

// Your real reading.db was made by the old schema.sql: it has the tables,
// some rows, and user_version 0. Migrating must keep every row.
func TestMigrateExistingVersion0DB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old := openPlain(t, path)
	schema, err := fs.ReadFile(migrationFiles, "migrations/0001_init.sql")
	if err != nil {
		t.Fatalf("read 0001: %v", err)
	}
	if _, err := old.Exec(string(schema)); err != nil {
		t.Fatalf("old schema: %v", err)
	}
	if _, err := old.Exec(`INSERT INTO books (title, author, total_pages) VALUES ('Dune', 'Frank Herbert', 412);
		INSERT INTO reading_sessions (book_id, start_page, end_page) VALUES (1, 0, 40);`); err != nil {
		t.Fatalf("old rows: %v", err)
	}
	if v := userVersion(t, old); v != 0 {
		t.Fatalf("setup: user_version = %d, want 0", v)
	}
	old.Close()

	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB on old file: %v", err)
	}
	defer db.Close()
	if got, want := userVersion(t, db), latestVersion(t); got != want {
		t.Errorf("user_version = %d, want %d", got, want)
	}
	var title, source string
	err = db.QueryRow(`SELECT b.title, s.source FROM reading_sessions s JOIN books b USING (book_id)`).Scan(&title, &source)
	if err != nil {
		t.Fatalf("old rows gone? %v", err)
	}
	if title != "Dune" || source != "api" {
		t.Errorf("got title %q source %q, want Dune / api (the column default for old rows)", title, source)
	}
}

// --- migrate itself, with fake files (fstest.MapFS) ---

func TestMigrateAppliesInOrderAndSkipsApplied(t *testing.T) {
	files := fstest.MapFS{
		// MapFS keys are paths; ReadDir sorts them by name, so the padding matters.
		"migrations/0001_create.sql": {Data: []byte(`CREATE TABLE log (step TEXT NOT NULL);`)},
		"migrations/0002_a.sql":      {Data: []byte(`INSERT INTO log VALUES ('2');`)},
		"migrations/0009_b.sql":      {Data: []byte(`INSERT INTO log VALUES ('9');`)},
		"migrations/0010_c.sql":      {Data: []byte(`INSERT INTO log VALUES ('10');`)},
	}
	db := openPlain(t, filepath.Join(t.TempDir(), "order.db"))
	if err := migrate(context.Background(), db, files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if v := userVersion(t, db); v != 10 {
		t.Errorf("user_version = %d, want 10", v)
	}

	// A new file appears later: only it runs.
	files["migrations/0011_d.sql"] = &fstest.MapFile{Data: []byte(`INSERT INTO log VALUES ('11');`)}
	if err := migrate(context.Background(), db, files); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	rows, err := db.Query("SELECT step FROM log ORDER BY rowid")
	if err != nil {
		t.Fatalf("query log: %v", err)
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		steps = append(steps, s)
	}
	if got := strings.Join(steps, ","); got != "2,9,10,11" {
		t.Errorf("applied steps = %s, want 2,9,10,11 (each once, in number order)", got)
	}
	if v := userVersion(t, db); v != 11 {
		t.Errorf("user_version = %d, want 11", v)
	}
}

// A broken file must leave no trace: not its first statement, not the
// version bump. The good files before it stay applied.
func TestMigrateBrokenRollsBack(t *testing.T) {
	files := fstest.MapFS{
		"migrations/0001_pets.sql":   {Data: []byte(`CREATE TABLE pets (name TEXT NOT NULL);`)},
		"migrations/0002_broken.sql": {Data: []byte(`ALTER TABLE pets ADD COLUMN age INTEGER; THIS IS NOT SQL;`)},
		"migrations/0003_never.sql":  {Data: []byte(`CREATE TABLE never (x INTEGER);`)},
	}
	db := openPlain(t, filepath.Join(t.TempDir(), "broken.db"))

	err := migrate(context.Background(), db, files)
	if err == nil {
		t.Fatal("migrate returned nil, want an error for 0002")
	}
	if !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Errorf("error %q should name the file that failed", err)
	}
	if v := userVersion(t, db); v != 1 {
		t.Errorf("user_version = %d, want 1 (0001 applied, 0002 rolled back)", v)
	}
	if cols := columns(t, db, "pets"); cols != "name" {
		t.Errorf("pets columns = %q, want just name: the ALTER must be rolled back too", cols)
	}
	if cols := columns(t, db, "never"); cols != "" {
		t.Errorf("table never exists (%q): migrate must stop at the first failure", cols)
	}
}

func TestMigrateBadFileName(t *testing.T) {
	for _, name := range []string{"schema.sql", "abc_init.sql"} {
		t.Run(name, func(t *testing.T) {
			files := fstest.MapFS{"migrations/" + name: {Data: []byte(`CREATE TABLE x (y INTEGER);`)}}
			db := openPlain(t, filepath.Join(t.TempDir(), "bad.db"))
			if err := migrate(context.Background(), db, files); err == nil {
				t.Errorf("migrate with %q returned nil, want an error about the name", name)
			}
			if v := userVersion(t, db); v != 0 {
				t.Errorf("user_version = %d, want 0", v)
			}
		})
	}
}
