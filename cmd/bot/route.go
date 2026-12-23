package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

const (
	rateLimitedText  = "I'm being rate-limited, try again in a minute or use /progress"
	tooManyStepsText = "Sorry, that took too many steps. Try /log or /progress."
	llmFailedText    = "Sorry, I can't think right now. Try /log or /progress."
)

func handleMessage(ctx context.Context, api *apiclient.Client, model *llm, logger *slog.Logger, text string, sentAt time.Time) string {
	if model == nil || strings.HasPrefix(text, "/") {
		return handleCommand(ctx, api, logger, text, sentAt)
	}

	resp, err := askLLM(ctx, model, api, text, sentAt)
	switch {
	case errors.Is(err, errRateLimited):
		return rateLimitedText
	case errors.Is(err, errTooManyRounds):
		return tooManyStepsText
	case err != nil:
		logger.Error("ask llm", "error", err)
		return llmFailedText
	case resp == "":
		return llmFailedText
	default:
		return resp
	}
}
