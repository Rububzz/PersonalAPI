package gcal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// writeGoogleFiles writes a fake client file (shaped like the one you downloaded
// from Cloud Console) and a token file (shaped like the one gcal-auth saves).
// tokenURL is where the oauth2 library sends refresh requests.
func writeGoogleFiles(t *testing.T, tokenURL string, tok oauth2.Token) (clientFile, tokenFile string) {
	t.Helper()
	dir := t.TempDir()
	clientFile = filepath.Join(dir, "google-client.json")
	client := fmt.Sprintf(`{"installed":{"client_id":"test-id","client_secret":"test-secret",
		"auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":%q,
		"redirect_uris":["http://localhost"]}}`, tokenURL)
	if err := os.WriteFile(clientFile, []byte(client), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenFile = filepath.Join(dir, "google-token.json")
	b, err := json.Marshal(tok)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return clientFile, tokenFile
}

// fakeTokenServer plays Google's token endpoint. It counts refreshes and
// hands out "fresh-access".
func fakeTokenServer(t *testing.T, refreshes *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*refreshes++
		r.ParseForm()
		if got := r.Form.Get("refresh_token"); got != "the-refresh-token" {
			t.Errorf("refresh request sent refresh_token %q, want the one from the token file", got)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fakeAPI records the Authorization header of each request.
func fakeAPI(t *testing.T, gotAuth *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotAuth = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"items":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLoadHTTPClientSendsTheSavedToken(t *testing.T) {
	var refreshes int
	tokenSrv := fakeTokenServer(t, &refreshes)
	clientFile, tokenFile := writeGoogleFiles(t, tokenSrv.URL, oauth2.Token{
		AccessToken:  "saved-access",
		TokenType:    "Bearer",
		RefreshToken: "the-refresh-token",
		Expiry:       time.Now().Add(time.Hour), // still valid: no refresh needed
	})

	hc, err := LoadHTTPClient(context.Background(), clientFile, tokenFile)
	if err != nil {
		t.Fatalf("LoadHTTPClient: %v", err)
	}
	var gotAuth string
	api := fakeAPI(t, &gotAuth)
	if _, err := New(hc, api.URL).ListCalendars(context.Background()); err != nil {
		t.Fatalf("ListCalendars through the loaded client: %v", err)
	}
	if gotAuth != "Bearer saved-access" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer saved-access")
	}
	if refreshes != 0 {
		t.Errorf("refreshed %d times, want 0 (the saved access token was still valid)", refreshes)
	}
}

// This is the "restart the API without signing in again" case: the access token
// from yesterday has expired, so the client must use the refresh token by itself.
func TestLoadHTTPClientRefreshesAnExpiredToken(t *testing.T) {
	var refreshes int
	tokenSrv := fakeTokenServer(t, &refreshes)
	clientFile, tokenFile := writeGoogleFiles(t, tokenSrv.URL, oauth2.Token{
		AccessToken:  "old-access",
		TokenType:    "Bearer",
		RefreshToken: "the-refresh-token",
		Expiry:       time.Now().Add(-time.Hour), // expired an hour ago
	})

	hc, err := LoadHTTPClient(context.Background(), clientFile, tokenFile)
	if err != nil {
		t.Fatalf("LoadHTTPClient: %v", err)
	}
	var gotAuth string
	api := fakeAPI(t, &gotAuth)
	if _, err := New(hc, api.URL).ListCalendars(context.Background()); err != nil {
		t.Fatalf("ListCalendars through the loaded client: %v", err)
	}
	if refreshes != 1 {
		t.Errorf("refreshed %d times, want 1 (use conf.Client so oauth2 refreshes for you)", refreshes)
	}
	if gotAuth != "Bearer fresh-access" {
		t.Errorf("Authorization = %q, want the refreshed token %q", gotAuth, "Bearer fresh-access")
	}
}

func TestLoadHTTPClientMissingTokenFile(t *testing.T) {
	clientFile, tokenFile := writeGoogleFiles(t, "http://127.0.0.1:1/token", oauth2.Token{RefreshToken: "x"})
	os.Remove(tokenFile) // never signed in

	_, err := LoadHTTPClient(context.Background(), clientFile, tokenFile)
	if err == nil {
		t.Fatal("got nil error for a missing token file")
	}
	// The API uses this to say "not connected, run gcal-auth" instead of a scary error.
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error %v: errors.Is(err, os.ErrNotExist) = false, want true (wrap with %%w)", err)
	}
}

func TestLoadHTTPClientRejectsBadFiles(t *testing.T) {
	t.Run("token without a refresh token", func(t *testing.T) {
		clientFile, tokenFile := writeGoogleFiles(t, "http://127.0.0.1:1/token", oauth2.Token{
			AccessToken: "a", Expiry: time.Now().Add(time.Hour),
		})
		if _, err := LoadHTTPClient(context.Background(), clientFile, tokenFile); err == nil {
			t.Error("got nil error: without a refresh token the client dies within the hour")
		}
	})
	t.Run("token file is not JSON", func(t *testing.T) {
		clientFile, tokenFile := writeGoogleFiles(t, "http://127.0.0.1:1/token", oauth2.Token{RefreshToken: "x"})
		os.WriteFile(tokenFile, []byte("not json"), 0o600)
		if _, err := LoadHTTPClient(context.Background(), clientFile, tokenFile); err == nil {
			t.Error("got nil error for a token file that isn't JSON")
		}
	})
	t.Run("client file is not a Google client file", func(t *testing.T) {
		clientFile, tokenFile := writeGoogleFiles(t, "http://127.0.0.1:1/token", oauth2.Token{RefreshToken: "x"})
		os.WriteFile(clientFile, []byte(`{"something":"else"}`), 0o600)
		if _, err := LoadHTTPClient(context.Background(), clientFile, tokenFile); err == nil {
			t.Error("got nil error for a client file without \"installed\"")
		}
	})
	t.Run("client file missing", func(t *testing.T) {
		clientFile, tokenFile := writeGoogleFiles(t, "http://127.0.0.1:1/token", oauth2.Token{RefreshToken: "x"})
		os.Remove(clientFile)
		if _, err := LoadHTTPClient(context.Background(), clientFile, tokenFile); err == nil {
			t.Error("got nil error for a missing client file")
		}
	})
}

func TestFilesFromEnv(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("GOOGLE_CLIENT_FILE", "")
		t.Setenv("GOOGLE_TOKEN_FILE", "")
		dir, err := os.UserConfigDir()
		if err != nil {
			t.Skip("no user config dir here:", err)
		}
		c, tok, err := FilesFromEnv()
		if err != nil {
			t.Fatalf("FilesFromEnv: %v", err)
		}
		if want := filepath.Join(dir, "personal-api", "google-client.json"); c != want {
			t.Errorf("client file = %q, want %q", c, want)
		}
		if want := filepath.Join(dir, "personal-api", "google-token.json"); tok != want {
			t.Errorf("token file = %q, want %q", tok, want)
		}
	})
	t.Run("env vars are full paths", func(t *testing.T) {
		t.Setenv("GOOGLE_CLIENT_FILE", "/tmp/x/client.json")
		t.Setenv("GOOGLE_TOKEN_FILE", "/tmp/y/token.json")
		c, tok, err := FilesFromEnv()
		if err != nil {
			t.Fatalf("FilesFromEnv: %v", err)
		}
		if c != "/tmp/x/client.json" || tok != "/tmp/y/token.json" {
			t.Errorf("got (%q, %q), want the env values unchanged", c, tok)
		}
	})
}
