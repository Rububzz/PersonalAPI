package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

const helpText = "commands: /log <book_id> <end_page>, /progress <book_id>, /addbook <title> | <author> | <pages> [| <edition>]"

func handleCommand(ctx context.Context, api *apiclient.Client, logger *slog.Logger, command string, sentAt time.Time) string {
	parts := strings.Fields(strings.TrimSpace(command))
	if len(parts) == 0 {
		return helpText
	}

	switch parts[0] {
	case "/progress":
		if len(parts) != 2 {
			return "usage: /progress <book_id>"
		}
		bookID := parts[1]
		id, err := strconv.Atoi(bookID)
		if err != nil {
			return "book_id must be a positive whole number"
		}
		if id <= 0 {
			return "book_id must be a positive whole number"
		}
		progress, err := api.Progress(ctx, id)
		if err != nil {
			logger.Error("get book progress: error", "error", err)
			return errorReply(err, id)
		}
		return fmt.Sprintf("book %d: page %d of %d (%.1f%%), %s",
			id, progress.CurrentPage, progress.TotalPages, progress.PercentComplete, progress.Status)
	case "/log":
		if len(parts) != 3 {
			return "usage: /log <book_id> <end_page>"
		}
		bookID := parts[1]
		id, err := strconv.Atoi(bookID)
		if err != nil {
			return "book_id must be a positive whole number"
		}
		if id <= 0 {
			return "book_id must be a positive whole number"
		}
		endpage, err := strconv.Atoi(parts[2])
		if err != nil {
			return "end_page must be a positive whole number"
		}
		if endpage <= 0 {
			return "end_page must be a positive whole number"
		}
		session, err := api.LogSession(ctx, id, endpage, sentAt)
		if err != nil {
			logger.Error("log reading session: error", "error", err)
			return errorReply(err, id)
		}
		return fmt.Sprintf("logged book %d: pages %d to %d (%d pages)",
			id, session.StartPage, session.EndPage, session.PagesRead)
	case "/addbook":
		rest := strings.TrimPrefix(strings.TrimSpace(command), "/addbook")
		parts = strings.Split(rest, "|")
		if len(parts) != 3 && len(parts) != 4 {
			return "usage: /addbook <title> | <author> | <pages> [| <edition>]"
		}
		title := strings.TrimSpace(parts[0])
		author := strings.TrimSpace(parts[1])
		totalPages, err := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err != nil || totalPages < 1 {
			return "total_pages must be a positive whole number"
		}
		edition := 1
		if len(parts) == 4 {
			n, err := strconv.Atoi(strings.TrimSpace(parts[3]))
			if err != nil || n < 1 {
				return "edition must be a positive whole number"
			}
			edition = n
		}
		book, err := api.CreateBook(ctx, title, author, edition, totalPages)
		if err != nil {
			logger.Error("create book: error", "error", err)
			return errorReply(err, 0)
		}
		return fmt.Sprintf("added %q by %s as book %d (%d pages)", book.Title, book.Author, book.BookID, book.TotalPages)

	default:
		return helpText

	}
}

func errorReply(err error, id int) string {
	var apiErr *apiclient.APIError
	if !errors.As(err, &apiErr) {
		// not an API answer at all → server down / timeout
		return "the API is not answering, try again later"
	}
	if apiErr.StatusCode == 404 {
		return fmt.Sprintf("book %d not found", id)
	}
	if len(apiErr.Fields) > 0 {
		// keys := the field names, sorted
		keys := make([]string, 0, len(apiErr.Fields))
		for key := range apiErr.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, key+" "+apiErr.Fields[key])
		}
		return strings.Join(parts, "; ")
	}
	return apiErr.Message
}
