package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeEnv writes content to a temp .env file and returns its path.
func writeEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// unsetForTest makes sure key is unset during the test and restored after.
// (t.Setenv remembers the old value and puts it back at cleanup.)
func unsetForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoadDotEnv(t *testing.T) {
	unsetForTest(t, "T_TOKEN", "T_URL", "T_SPACED", "T_DOUBLE", "T_SINGLE", "T_EXPORTED", "T_EQUALS", "T_LAST")
	path := writeEnv(t, `# a comment line
T_TOKEN=123:abc

   # indented comment
T_URL=http://127.0.0.1:8080
T_SPACED = padded value
T_DOUBLE="two words"
T_SINGLE='it is quoted'
export T_EXPORTED=yes
T_EQUALS=a=b=c
T_LAST=no newline at the end`)

	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	want := map[string]string{
		"T_TOKEN":    "123:abc",
		"T_URL":      "http://127.0.0.1:8080",
		"T_SPACED":   "padded value", // spaces around = and the value trimmed
		"T_DOUBLE":   "two words",    // one pair of quotes removed
		"T_SINGLE":   "it is quoted", // single quotes too
		"T_EXPORTED": "yes",          // "export " prefix allowed
		"T_EQUALS":   "a=b=c",        // split at the FIRST = only
		"T_LAST":     "no newline at the end",
	}
	for k, v := range want {
		if got := os.Getenv(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

// A variable that's already set (by the shell, launchd or a test) wins.
func TestLoadDotEnvExistingWins(t *testing.T) {
	t.Setenv("T_PORT", "9999")
	unsetForTest(t, "T_NEW")
	path := writeEnv(t, "T_PORT=8080\nT_NEW=from-file\n")
	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	if got := os.Getenv("T_PORT"); got != "9999" {
		t.Errorf("T_PORT = %q, want 9999 (the existing value must not be overwritten)", got)
	}
	if got := os.Getenv("T_NEW"); got != "from-file" {
		t.Errorf("T_NEW = %q, want from-file", got)
	}
}

// "LLM_API_KEY=" must set an empty value (AI off), not be skipped or fail.
func TestLoadDotEnvEmptyValue(t *testing.T) {
	unsetForTest(t, "T_EMPTY")
	if err := loadDotEnv(writeEnv(t, "T_EMPTY=\n")); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	if v, ok := os.LookupEnv("T_EMPTY"); !ok || v != "" {
		t.Errorf("T_EMPTY = %q (set: %v), want set to empty", v, ok)
	}
}

// No .env is fine: settings may come from the real environment only.
func TestLoadDotEnvMissingFile(t *testing.T) {
	if err := loadDotEnv(filepath.Join(t.TempDir(), "nope.env")); err != nil {
		t.Errorf("loadDotEnv(missing) = %v, want nil", err)
	}
}

// A broken line is an error that says WHERE, but never prints the line:
// it may contain a secret.
func TestLoadDotEnvBadLineHidesContent(t *testing.T) {
	unsetForTest(t, "T_OK")
	path := writeEnv(t, "T_OK=1\n# fine\nsupersecrettoken123\n")
	err := loadDotEnv(path)
	if err == nil {
		t.Fatal("loadDotEnv returned nil for a line without =, want an error")
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Errorf("error %q should name line 3", err)
	}
	if strings.Contains(err.Error(), "supersecrettoken123") {
		t.Errorf("error %q leaks the line's content", err)
	}
}

// A path that exists but can't be read as a file (a folder) is an error,
// not a silent success with nothing loaded.
func TestLoadDotEnvUnreadable(t *testing.T) {
	if err := loadDotEnv(t.TempDir()); err == nil {
		t.Error("loadDotEnv(a directory) returned nil, want an error (check scanner.Err())")
	}
}
