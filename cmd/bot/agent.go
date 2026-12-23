package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

var errTooManyRounds = errors.New("llm: too many tool rounds")

func bookTools() []tool {
	tools := []tool{}
	//list_books
	var listBooksTool tool
	listBooksTool.Type = "function"
	listBooksTool.Function.Name = "list_books"
	listBooksTool.Function.Description = "List all books in the database"
	listBooksTool.Function.Parameters = map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
	tools = append(tools, listBooksTool)

	//get_progress(book_id)
	var getProgressTool tool
	getProgressTool.Type = "function"
	getProgressTool.Function.Name = "get_progress"
	getProgressTool.Function.Description = "Get the reading progress of a book by its ID"
	getProgressTool.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"book_id": map[string]any{
				"type":        "integer",
				"description": "the ID of the book to get progress for",
			},
		},
		"required": []string{"book_id"},
	}
	tools = append(tools, getProgressTool)

	//log_session(book_id, end_page)
	var logSessionTool tool
	logSessionTool.Type = "function"
	logSessionTool.Function.Name = "log_session"
	logSessionTool.Function.Description = "Log the session of the book reading"
	logSessionTool.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"end_page": map[string]any{
				"type":        "integer",
				"description": "ending page of the session",
			},
			"book_id": map[string]any{
				"type":        "integer",
				"description": "the ID of the book to log session for",
			},
		},
		"required": []string{"book_id", "end_page"},
	}
	tools = append(tools, logSessionTool)

	//create_book(title, author, total_pages, edition optional)
	var createBookTool tool
	createBookTool.Type = "function"
	createBookTool.Function.Name = "create_book"
	createBookTool.Function.Description = "Create a new Book"
	createBookTool.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title": map[string]any{
				"type":        "string",
				"description": "title of the book",
			},
			"author": map[string]any{
				"type":        "string",
				"description": "author of the book",
			},
			"edition": map[string]any{
				"type":        "integer",
				"description": "edition of the book",
			},
			"total_pages": map[string]any{
				"type":        "integer",
				"description": "total pages of the book",
			},
		},
		"required": []string{"title", "author", "total_pages"},
	}
	tools = append(tools, createBookTool)
	return tools
}

func askLLM(ctx context.Context, model *llm, api *apiclient.Client, text string, sentAt time.Time) (string, error) {
	messages := []chatMessage{
		{Role: "system", Content: "You track the user's reading. Use the tools. Reply in one or two short sentences."},
		{Role: "user", Content: text},
	}
	tools := bookTools()

	for i := 0; i < 3; i++ {
		reply, err := model.chat(ctx, messages, tools)
		if err != nil {
			return "", err
		}
		if len(reply.ToolCalls) == 0 {
			return reply.Content, nil
		}

		messages = append(messages, reply)
		for _, call := range reply.ToolCalls {
			result := runTool(ctx, api, call, sentAt)
			messages = append(messages, chatMessage{
				Role:       "tool",
				Content:    result,
				ToolCallID: call.ID,
			})
		}
	}
	return "", errTooManyRounds
}

func runTool(ctx context.Context, api *apiclient.Client, call toolCall, sentAt time.Time) string {
	switch call.Function.Name {
	case "list_books":
		books, err := api.ListBooks(ctx)
		if err != nil {
			return toolError(errorReply(err, 0))
		}
		b, _ := json.Marshal(books)
		return string(b)
	case "get_progress":
		var args struct {
			BookID int `json:"book_id"`
		}
		err := json.Unmarshal([]byte(call.Function.Arguments), &args)
		if err != nil {
			return toolError("invalid arguments")
		}
		if args.BookID <= 0 {
			return toolError("invalid arguments")
		}
		progress, err := api.Progress(ctx, args.BookID)
		if err != nil {
			return toolError(errorReply(err, args.BookID))
		}
		b, _ := json.Marshal(progress)
		return string(b)
	case "log_session":
		var args struct {
			BookID  int `json:"book_id"`
			EndPage int `json:"end_page"`
		}
		err := json.Unmarshal([]byte(call.Function.Arguments), &args)
		if err != nil {
			return toolError("invalid arguments")
		}
		if args.BookID <= 0 {
			return toolError("invalid arguments")
		}
		if args.EndPage <= 0 {
			return toolError("invalid arguments")
		}
		sess, err := api.LogSession(ctx, args.BookID, args.EndPage, sentAt)
		if err != nil {
			return toolError(errorReply(err, args.BookID))
		}
		b, _ := json.Marshal(sess)
		return string(b)
	case "create_book":
		var args struct {
			Title      string `json:"title"`
			Author     string `json:"author"`
			Edition    int    `json:"edition"`
			TotalPages int    `json:"total_pages"`
		}
		err := json.Unmarshal([]byte(call.Function.Arguments), &args)
		if err != nil {
			return toolError("invalid arguments")
		}
		if args.Edition == 0 {
			args.Edition = 1
		}

		if args.Edition < 0 {
			return toolError("invalid arguments")
		}
		if args.TotalPages < 1 {
			return toolError("invalid arguments")
		}
		book, err := api.CreateBook(ctx, args.Title, args.Author, args.Edition, args.TotalPages)
		if err != nil {
			return toolError(errorReply(err, 0))
		}
		b, _ := json.Marshal(book)
		return string(b)
	default:
		return toolError("unknown tool")
	}
}

// toolError builds the JSON error result the model gets back,
// e.g. {"error":"book 9 not found"}.
func toolError(msg string) string {
	b, err := json.Marshal(map[string]string{"error": msg})
	if err != nil {
		return `{"error":"internal error"}`
	}
	return string(b)
}
