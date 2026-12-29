package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// --- callbackHandler ---------------------------------------------------------

func TestCallbackHandler(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantCode   string // "" means we expect an error instead
	}{
		{"good callback", "?state=abc&code=4/xyz", http.StatusOK, "4/xyz"},
		{"user clicked Cancel", "?state=abc&error=access_denied", http.StatusBadRequest, ""},
		{"wrong state (possible CSRF)", "?state=evil&code=4/xyz", http.StatusBadRequest, ""},
		{"missing state", "?code=4/xyz", http.StatusBadRequest, ""},
		{"no code", "?state=abc", http.StatusBadRequest, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := make(chan authResult, 1)
			h := callbackHandler("abc", results)

			rec := httptest.NewRecorder()
			h(rec, httptest.NewRequest(http.MethodGet, "/callback"+tt.query, nil))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			select {
			case res := <-results:
				if tt.wantCode != "" {
					if res.Err != nil || res.Code != tt.wantCode {
						t.Errorf("result = {Code:%q Err:%v}, want Code %q and no error", res.Code, res.Err, tt.wantCode)
					}
				} else {
					if res.Err == nil {
						t.Errorf("result has no error (Code %q), want an error", res.Code)
					}
					if res.Code != "" {
						t.Errorf("result.Code = %q on a failed callback, want empty", res.Code)
					}
				}
			default:
				t.Fatal("handler sent nothing on the results channel")
			}
		})
	}
}

// The browser can hit the callback twice (reload, or the user goes back).
// The second request must not block forever on a full channel.
func TestCallbackHandlerSecondHitDoesNotBlock(t *testing.T) {
	results := make(chan authResult, 1)
	h := callbackHandler("abc", results)

	h(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/callback?state=abc&code=first", nil))

	done := make(chan struct{})
	go func() {
		h(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/callback?state=abc&code=second", nil))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("second callback blocked: use select with a default case when sending")
	}
	if res := <-results; res.Code != "first" {
		t.Errorf("kept code %q, want the first one", res.Code)
	}
}

// --- saveToken ---------------------------------------------------------------

func testToken() *oauth2.Token {
	return &oauth2.Token{
		AccessToken:  "ya29.access",
		RefreshToken: "1//refresh",
		TokenType:    "Bearer",
		Expiry:       time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
	}
}

func TestSaveTokenCreatesDirAndPrivateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "personal-api", "google-token.json")

	if err := saveToken(path, testToken()); err != nil {
		t.Fatalf("saveToken: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("token file missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file permissions = %o, want 600", perm)
	}
}

func TestSaveTokenRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "google-token.json")
	want := testToken()
	if err := saveToken(path, want); err != nil {
		t.Fatalf("saveToken: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The API (14a step 2) will read this file with json.Unmarshal into an oauth2.Token.
	got, err := decodeTokenForTest(data)
	if err != nil {
		t.Fatalf("saved file is not a JSON oauth2.Token: %v\n%s", err, data)
	}
	if got.RefreshToken != want.RefreshToken || got.AccessToken != want.AccessToken || !got.Expiry.Equal(want.Expiry) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

// Running the sign-in command again overwrites the token; a file that
// someone loosened to 0644 must end up private again.
func TestSaveTokenOverwriteStaysPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "google-token.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveToken(path, testToken()); err != nil {
		t.Fatalf("saveToken: %v", err)
	}
	info, _ := os.Stat(path)
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("after overwrite permissions = %o, want 600 (WriteFile keeps an existing file's mode)", perm)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "old") {
		t.Errorf("old content still there: %s", data)
	}
}

// --- loadConfig --------------------------------------------------------------

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_FILE", "")
	t.Setenv("GOOGLE_TOKEN_FILE", "")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	dir, err := os.UserConfigDir() // ~/Library/Application Support on macOS
	if err != nil {
		t.Skip("no user config dir on this machine")
	}
	wantClient := filepath.Join(dir, "personal-api", "google-client.json")
	wantToken := filepath.Join(dir, "personal-api", "google-token.json")
	if cfg.ClientFile != wantClient {
		t.Errorf("ClientFile = %q, want %q", cfg.ClientFile, wantClient)
	}
	if cfg.TokenFile != wantToken {
		t.Errorf("TokenFile = %q, want %q", cfg.TokenFile, wantToken)
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_FILE", "/tmp/c.json")
	t.Setenv("GOOGLE_TOKEN_FILE", "/tmp/t.json")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ClientFile != "/tmp/c.json" || cfg.TokenFile != "/tmp/t.json" {
		t.Errorf("cfg = %+v, want the env values", cfg)
	}
}

func decodeTokenForTest(data []byte) (*oauth2.Token, error) {
	var tok oauth2.Token
	err := json.Unmarshal(data, &tok)
	return &tok, err
}
