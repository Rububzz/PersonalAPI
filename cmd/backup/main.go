package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

type config struct {
	DBPath    string
	BackupDir string
	Keep      int
}

func loadConfig() (config, error) {
	DBPath := os.Getenv("DB_PATH")
	if DBPath == "" {
		DBPath = "reading.db"
	}
	BackupDir := os.Getenv("BACKUP_DIR")
	if BackupDir == "" {
		BackupDir = "backups"
	}
	Keep := 7
	keepStr := os.Getenv("BACKUP_KEEP")
	if keepStr != "" {
		var err error
		Keep, err = strconv.Atoi(keepStr)
		if err != nil || Keep < 1 {
			return config{}, fmt.Errorf("invalid BACKUP_KEEP: %w", err)
		}
	}
	return config{
		DBPath:    DBPath,
		BackupDir: BackupDir,
		Keep:      Keep,
	}, nil
}

func backupDB(ctx context.Context, db *sql.DB, dir string, now time.Time) (string, error) {
	timenow := now.UTC().Format("2006-01-02T150405Z")
	err := os.MkdirAll(dir, 0755)
	if err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	backupPath := filepath.Join(dir, "reading-"+timenow+".db")
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", backupPath)
	if err != nil {
		return "", fmt.Errorf("backup database: %w", err)
	}
	checkDB, err := sql.Open("sqlite", "file:"+backupPath+"?mode=ro")
	if err != nil {
		return "", fmt.Errorf("open backup database: %w", err)
	}
	defer checkDB.Close()

	var result string
	err = checkDB.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result)
	if err != nil {
		return "", fmt.Errorf("check backup integrity: %w", err)
	}
	if result != "ok" {
		return "", fmt.Errorf("backup integrity check failed: %s", result)
	}
	return backupPath, nil
}

func pruneBackups(dir string, keep int) error {
	files, err := filepath.Glob(filepath.Join(dir, "reading-*.db"))
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}
	if keep < 1 {
		return fmt.Errorf("keep must be at least 1")
	}
	if len(files) <= keep {
		return nil
	}
	for len(files) > keep {
		oldest := files[0]
		err := os.Remove(oldest)
		if err != nil {
			return fmt.Errorf("remove backup %s: %w", oldest, err)
		}
		files = files[1:]
	}
	return nil
}

func main() {
	ctx := context.Background()
	configurations, err := loadConfig()
	if err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)", configurations.DBPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	backupPath, err := backupDB(ctx, db, configurations.BackupDir, now)
	if err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
	if err = pruneBackups(configurations.BackupDir, configurations.Keep); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
	log.Println("Backup created at:", backupPath)
}
