package gcal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Scopes is what cmd/gcal-auth asks Google for. One list, shared, so the
// sign-in command and the API can't drift apart.
var Scopes = []string{
	"https://www.googleapis.com/auth/calendar.events.readonly",
	"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
	"https://www.googleapis.com/auth/calendar.app.created",
}

// FilesFromEnv says where the OAuth client file and the token file live:
// GOOGLE_CLIENT_FILE / GOOGLE_TOKEN_FILE (full paths) if set, otherwise
// ~/Library/Application Support/personal-api/google-{client,token}.json.
// Moved here from cmd/gcal-auth's loadConfig so the API reads the token from
// exactly the place gcal-auth wrote it.
func FilesFromEnv() (clientFile, tokenFile string, err error) {
	dir, err := os.UserConfigDir() // ~/Library/Application Support on macOS
	if err != nil {
		return "", "", err
	}
	clientFile = os.Getenv("GOOGLE_CLIENT_FILE")
	if clientFile == "" {
		clientFile = filepath.Join(dir, "personal-api", "google-client.json")
	}
	tokenFile = os.Getenv("GOOGLE_TOKEN_FILE")
	if tokenFile == "" {
		tokenFile = filepath.Join(dir, "personal-api", "google-token.json")
	}
	return clientFile, tokenFile, nil
}

// TODO(step 3, yours): LoadHTTPClient(ctx, clientFile, tokenFile) (*http.Client, error)
// See lessons/14a3-calendar-week-basics.md.
func LoadHTTPClient(ctx context.Context, clientFile, tokenFile string) (*http.Client, error) {
	cfile, err := os.ReadFile(clientFile)
	if err != nil {
		return nil, err
	}
	cfg, err := google.ConfigFromJSON(cfile, Scopes...)
	if err != nil {
		return nil, err
	}
	readCfg, err := os.ReadFile(tokenFile)
	if err != nil {
		return nil, err
	}
	var tok oauth2.Token
	err = json.Unmarshal(readCfg, &tok)
	if err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		return nil, errors.New("token file has no refresh token: run gcal-auth again")
	}
	return cfg.Client(ctx, &tok), nil
}
