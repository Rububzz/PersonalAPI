package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

func migrate(ctx context.Context, db *sql.DB, files fs.FS) error {
	var current int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}

	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		return err
	}

	for _, e := range entries {
		numText, _, ok := strings.Cut(e.Name(), "_")
		if !ok {
			return fmt.Errorf("migration %q: name must look like 0001_name.sql", e.Name())
		}
		vers, err := strconv.Atoi(numText)
		if err != nil {
			return fmt.Errorf("migration %q: name must look like 0001_name.sql", e.Name())
		}
		if vers <= current {
			continue
		}

		body, err := fs.ReadFile(files, "migrations/"+e.Name())
		if err != nil {
			return err
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", e.Name(), err)
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", vers)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		fmt.Println("applied", e.Name())
		current = vers
	}
	return nil
}
