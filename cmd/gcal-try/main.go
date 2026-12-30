// gcal-try is a throwaway check for 14b against the REAL Google Calendar
// (Claude wrote it; it only calls your internal/gcal methods).
//
//	go run ./cmd/gcal-try create    makes "AI Plan" if missing, adds a 30-min "gcal-try test block"
//	                                starting in 15 minutes (10-min popup), saves it to a temp file
//	   -> check your phone: the block is there; you get the reminder 10 min before
//	   -> edit the block on your phone (change the title or time)
//	go run ./cmd/gcal-try stale     tries to update it with the SAVED (old) etag: expect 412,
//	                                then lists it again to show the new etag
//	   -> optional: on your phone, add your own event to the AI Plan calendar
//	go run ./cmd/gcal-try cleanup   deletes the test block; refuses any AI Plan event without the tag
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
)

const (
	calendarName = "Ruby's Plan"
	tryBlockID   = "gcal-try-1"
)

var savedFile = filepath.Join(os.TempDir(), "gcal-try.json")

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/gcal-try create|stale|cleanup")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(cmd string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	clientFile, tokenFile, err := gcal.FilesFromEnv()
	if err != nil {
		return err
	}
	hc, err := gcal.LoadHTTPClient(context.Background(), clientFile, tokenFile)
	if err != nil {
		return fmt.Errorf("load token (did you run gcal-auth?): %w", err)
	}
	c := gcal.New(hc, gcal.DefaultBaseURL)

	calID, err := c.EnsureCalendar(ctx, calendarName)
	if err != nil {
		return fmt.Errorf("ensure %q: %w", calendarName, err)
	}
	fmt.Printf("%q calendar id: %s\n", calendarName, calID)

	switch cmd {
	case "create":
		start := time.Now().Add(15 * time.Minute).Truncate(time.Minute)
		ev, err := c.CreateEvent(ctx, calID, gcal.EventInput{
			Summary: "gcal-try test block",
			Start:   start,
			End:     start.Add(30 * time.Minute),
			BlockID: tryBlockID,
		})
		if err != nil {
			return fmt.Errorf("create: %w", err)
		}
		printEvent("created", ev)
		b, _ := json.Marshal(ev)
		if err := os.WriteFile(savedFile, b, 0o600); err != nil {
			return err
		}
		fmt.Println("saved to", savedFile)
		fmt.Println("Now check your phone, then edit the block there and run: go run ./cmd/gcal-try stale")

	case "stale":
		b, err := os.ReadFile(savedFile)
		if err != nil {
			return fmt.Errorf("run create first: %w", err)
		}
		var old gcal.Event
		if err := json.Unmarshal(b, &old); err != nil {
			return err
		}
		printEvent("saved (old etag)", old)
		_, err = c.UpdateEvent(ctx, old, gcal.EventInput{
			Summary: "gcal-try overwrite attempt", Start: old.Start, End: old.End,
		})
		var apiErr *gcal.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusPreconditionFailed:
			fmt.Println("OK: Google refused the stale etag with 412, so your phone edit is safe.")
		case err != nil:
			return fmt.Errorf("update: %w", err)
		default:
			fmt.Println("Update WENT THROUGH: the etag hadn't changed. Did you edit the block on your phone first?")
		}
		cur, err := findOnCalendar(ctx, c, calID, old.ID)
		if err != nil {
			return err
		}
		printEvent("now on Google", cur)

	case "cleanup":
		evs, err := listAround(ctx, c, calID)
		if err != nil {
			return err
		}
		for _, ev := range evs {
			if ev.BlockID != "" && ev.BlockID != tryBlockID {
				continue // a real planner block: leave it
			}
			err := c.DeleteEvent(ctx, ev)
			switch {
			case errors.Is(err, gcal.ErrNotOurs):
				fmt.Printf("REFUSED (no tag, not ours): %q\n", ev.Summary)
			case err != nil:
				return fmt.Errorf("delete %q: %w", ev.Summary, err)
			default:
				fmt.Printf("deleted: %q\n", ev.Summary)
			}
		}
		os.Remove(savedFile)

	default:
		return fmt.Errorf("unknown command %q (want create, stale or cleanup)", cmd)
	}
	return nil
}

func listAround(ctx context.Context, c *gcal.Client, calID string) ([]gcal.Event, error) {
	now := time.Now()
	return c.ListEvents(ctx, calID, now.AddDate(0, 0, -1), now.AddDate(0, 0, 8))
}

func findOnCalendar(ctx context.Context, c *gcal.Client, calID, eventID string) (gcal.Event, error) {
	evs, err := listAround(ctx, c, calID)
	if err != nil {
		return gcal.Event{}, err
	}
	for _, ev := range evs {
		if ev.ID == eventID {
			return ev, nil
		}
	}
	return gcal.Event{}, fmt.Errorf("event %s not found on %q (deleted on the phone?)", eventID, calendarName)
}

func printEvent(label string, ev gcal.Event) {
	fmt.Printf("%-17s %q %s-%s  etag=%s  block_id=%q\n", label+":", ev.Summary,
		ev.Start.Format("Mon 15:04"), ev.End.Format("15:04"), ev.ETag, ev.BlockID)
}
