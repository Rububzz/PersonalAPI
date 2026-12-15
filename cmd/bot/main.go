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
)

func loadConfig() (config, error) {
	TelegramAPIURL := os.Getenv("TELEGRAM_API_URL")
	if TelegramAPIURL == "" {
		TelegramAPIURL = "https://api.telegram.org"
	}

	if os.Getenv("TELEGRAM_TOKEN") == "" {
		return config{}, fmt.Errorf("TELEGRAM_TOKEN environment variable is required")
	}
	if os.Getenv("ALLOWED_USER_ID") == "" {
		return config{}, fmt.Errorf("ALLOWED_USER_ID environment variable is required")
	}

	return config{
		TelegramToken:  os.Getenv("TELEGRAM_TOKEN"),
		AllowedUserID:  os.Getenv("ALLOWED_USER_ID"),
		TelegramAPIURL: TelegramAPIURL,
	}, nil

}

func run(logger *slog.Logger) error {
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
				sendErr := telegramClient.sendMessage(ctx, update.Message.Chat.ID, fmt.Sprintf("you said: %s", update.Message.Text))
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
