// Command bot will be the Telegram bot for the reading API (exercise 11).
// It is a separate program that talks to the API over HTTP.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

func loadConfig() (config, error) {
	TelegramAPIURL := os.Getenv("TELEGRAM_API_URL")
	if TelegramAPIURL == "" {
		TelegramAPIURL = "https://api.telegram.org"
	}
	APIURL := os.Getenv("API_URL")
	if APIURL == "" {
		APIURL = "http://127.0.0.1:8080"
	}
	if os.Getenv("TELEGRAM_TOKEN") == "" {
		return config{}, fmt.Errorf("TELEGRAM_TOKEN environment variable is required")
	}
	if os.Getenv("ALLOWED_USER_ID") == "" {
		return config{}, fmt.Errorf("ALLOWED_USER_ID environment variable is required")
	}

	LLMBaseURL := os.Getenv("LLM_BASE_URL")
	if LLMBaseURL == "" {
		LLMBaseURL = "https://api.groq.com/openai/v1"
	}

	LLMModel := os.Getenv("LLM_MODEL")
	if LLMModel == "" {
		LLMModel = "openai/gpt-oss-120b"
	}

	return config{
		TelegramToken:  os.Getenv("TELEGRAM_TOKEN"),
		AllowedUserID:  os.Getenv("ALLOWED_USER_ID"),
		TelegramAPIURL: TelegramAPIURL,
		APIURL:         APIURL,
		LLMBaseURL:     LLMBaseURL,
		LLMAPIKey:      os.Getenv("LLM_API_KEY"),
		LLMModel:       LLMModel,
	}, nil

}

func run(logger *slog.Logger) error {
	if err := loadDotEnv(".env"); err != nil {
		return fmt.Errorf("load dotenv: %w", err)
	}
	c, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	allowedUser, err := strconv.ParseInt(c.AllowedUserID, 10, 64)
	if err != nil {
		return fmt.Errorf("parse allowed user ID: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	telegramClient := &telegram{
		baseURL: c.TelegramAPIURL,
		token:   c.TelegramToken,
		client: &http.Client{
			Timeout: 40 * time.Second,
		},
	}
	offset := 0
	apiClient := apiclient.New(c.APIURL)
	var model *llm
	if c.LLMAPIKey != "" {
		model = &llm{
			baseURL: c.LLMBaseURL,
			apiKey:  c.LLMAPIKey,
			model:   c.LLMModel,
			client: &http.Client{
				Timeout: 30 * time.Second,
			},
		}
		logger.Info("llm enabled:", "llm model", c.LLMModel)
	} else {
		logger.Info("llm disabled")
	}
	for ctx.Err() == nil {
		updates, err := telegramClient.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			logger.Error("get updates: error", "error", err)
			time.Sleep(3 * time.Second)
			continue
		}
		for _, update := range updates {
			offset = update.UpdateID + 1
			if update.Message != nil {
				if update.Message.From.ID != allowedUser {
					// Ignore messages from unauthorized users
					logger.Info("ignoring message from unauthorized user", "user_id", update.Message.From.ID)
					continue
				}
				senttime := messageTime(update.Message.Date, time.Now())
				reply := handleMessage(ctx, apiClient, model, logger, update.Message.Text, senttime)
				sendErr := telegramClient.sendMessage(ctx, update.Message.Chat.ID, reply)
				if sendErr != nil {
					logger.Error("send message: error", "error", sendErr)
				}
			}
		}
	}
	logger.Info("bot shutting down")
	return nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("bot: error", "error", err)
		os.Exit(1)
	}
}
