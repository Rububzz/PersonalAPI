package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

type config struct{ ClientFile, TokenFile string }

func loadConfig() (config, error) {
	dir, err := os.UserConfigDir() // ~/Library/Application Support on macOS
	if err != nil {
		return config{}, err
	}
	clientFile := os.Getenv("GOOGLE_CLIENT_FILE")
	path := filepath.Join(dir, "personal-api")
	if clientFile == "" {
		path = filepath.Join(path, "google-client.json")
	} else {
		path = clientFile
	}
	tokenFile := os.Getenv("GOOGLE_TOKEN_FILE")
	if tokenFile == "" {
		tokenFile = filepath.Join(dir, "personal-api", "google-token.json")
	}
	return config{ClientFile: path, TokenFile: tokenFile}, nil
}

type authResult struct {
	Code string
	Err  error
}

func callbackHandler(wantState string, results chan<- authResult) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var res authResult
		q := r.URL.Query()
		err := q.Get("error")
		if err != "" {
			res.Err = fmt.Errorf("auth error: %s", err)
		} else if state := q.Get("state"); state != wantState {
			res.Err = fmt.Errorf("invalid state: got %q", state)
		} else if code := q.Get("code"); code == "" {
			res.Err = fmt.Errorf("missing code")
		} else {
			res.Code = code
		}

		if res.Err != nil {
			http.Error(w, res.Err.Error(), http.StatusBadRequest)
		} else {
			fmt.Fprintln(w, "Authorization successful. You can close this window.")
		}
		select {
		case results <- res:
		default:
		}
	}
}

func saveToken(path string, tok *oauth2.Token) error {
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	b, err := json.Marshal(tok)
	if err != nil {
		return fmt.Errorf("marshal token: %w", err)
	}
	err = os.WriteFile(path, b, 0o600)
	if err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	err = os.Chmod(path, 0o600)
	if err != nil {
		return fmt.Errorf("chmod token file: %w", err)
	}
	return nil
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	data, err := os.ReadFile(cfg.ClientFile)
	if err != nil {
		return err
	}
	conf, err := google.ConfigFromJSON(data, "https://www.googleapis.com/auth/calendar.events.readonly", "https://www.googleapis.com/auth/calendar.calendarlist.readonly", "https://www.googleapis.com/auth/calendar.app.created")
	if err != nil {
		return err
	}

	addr := "127.0.0.1:0"
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	fmt.Println("Listening on", ln.Addr())

	conf.RedirectURL = "http://" + ln.Addr().String() + "/callback"
	b := make([]byte, 16)
	_, err = rand.Read(b)
	if err != nil {
		return err
	}
	state := base64.RawURLEncoding.EncodeToString(b)

	verifier := oauth2.GenerateVerifier()
	url := conf.AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.ApprovalForce,
		oauth2.S256ChallengeOption(verifier))
	fmt.Println("Open this url to sign in:", url)

	_ = exec.Command("open", url).Start()

	results := make(chan authResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", callbackHandler(state, results))

	srv := &http.Server{
		Handler: mux,
	}

	go srv.Serve(ln)

	defer srv.Close()

	select {
	case res := <-results:
		if res.Err != nil {
			return res.Err
		}
		tok, err := conf.Exchange(ctx, res.Code, oauth2.VerifierOption(verifier))
		if err != nil {
			return fmt.Errorf("exchange code for token: %w", err)
		}
		if tok.RefreshToken == "" {
			return fmt.Errorf("no refresh token returned; try deleting the existing token file and re-running")
		}
		err = saveToken(cfg.TokenFile, tok)
		if err != nil {
			return fmt.Errorf("save token: %w", err)
		}
		client := conf.Client(ctx, tok)
		resp, err := client.Get("https://www.googleapis.com/calendar/v3/users/me/calendarList")
		if err != nil {
			return fmt.Errorf("get calendar list: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("get calendar list: unexpected status code %d", resp.StatusCode)
		}
		var list struct {
			Items []struct {
				Summary string `json:"summary"`
			} `json:"items"`
		}
		err = json.NewDecoder(resp.Body).Decode(&list)
		if err != nil {
			return fmt.Errorf("decode calendar list: %w", err)
		}
		for _, item := range list.Items {
			fmt.Println("Calendar:", item.Summary)
		}

	case <-time.After(3 * time.Minute):
		return fmt.Errorf("timeout waiting for auth result")

	case <-ctx.Done():
		return fmt.Errorf("interrupted")
	}

	return nil
}

func main() {
	err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
