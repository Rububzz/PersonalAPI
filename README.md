# Personal API

A small reading tracker I built to learn Go in depth: a JSON HTTP API backed by SQLite, plus a Telegram bot that lets me log reading sessions and check progress from my phone.

Standard library first: `net/http` (Go 1.22 routing), `database/sql`, `log/slog`, `httptest`. The only dependency is a pure-Go SQLite driver ([`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite)), so there is no CGO and no C compiler needed.

## Architecture

```mermaid
flowchart LR
    me["📱 Me in Telegram"] <--> tg["Telegram Bot API<br/>api.telegram.org"]
    tg <-- "long polling<br/>getUpdates / sendMessage" --> bot["cmd/bot<br/>Telegram bot"]
    bot -- "uses" --> client["internal/apiclient<br/>typed HTTP client"]
    client -- "HTTP + JSON" --> api["cmd/api<br/>REST API"]
    curl["curl / any HTTP client"] -- "HTTP + JSON" --> api
    api -- "database/sql" --> db[("SQLite<br/>reading.db")]
```

- **`cmd/api`**: the REST API. Owns the database; nothing else touches it.
- **`cmd/bot`**: a separate program. It polls Telegram for messages, only answers one allowed user ID, and turns `/log` and `/progress` into API calls.
- **`internal/apiclient`**: a typed Go client for the API (timeouts, `context`, API errors as `*APIError`). `internal/` means only this module can import it.

The bot talks to the API over HTTP rather than reading the database directly, so the API stays the single owner of the data and its rules.

## Project layout

```
cmd/
  api/                 REST API (package main) + its tests + schema.sql (embedded)
  bot/                 Telegram bot (package main) + its tests
internal/
  apiclient/           HTTP client used by the bot
.github/workflows/     CI: vet, gofmt, tests with -race
```

## Running it

Requires Go 1.26+.

### 1. The API

```sh
go run ./cmd/api
# listening on :8080, creates reading.db on first start
```

| Variable  | Default      | Meaning              |
|-----------|--------------|----------------------|
| `PORT`    | `8080`       | port to listen on    |
| `DB_PATH` | `reading.db` | SQLite database file |

Try it:

```sh
curl -X POST localhost:8080/books \
  -H 'Content-Type: application/json' \
  -d '{"title":"Dune","author":"Frank Herbert","total_pages":412}'

curl -X POST localhost:8080/books/1/sessions \
  -H 'Content-Type: application/json' \
  -d '{"end_page":40}'

curl localhost:8080/books/1/progress
```

### 2. The Telegram bot

1. Create a bot with [@BotFather](https://t.me/BotFather) and copy its token.
2. Put the settings in a `.env` file in the project root (it is git-ignored; never commit the token):

   ```sh
   TELEGRAM_TOKEN=123456:ABC...
   ALLOWED_USER_ID=0
   ```

3. Start the API (step 1), then in a second terminal:

   ```sh
   set -a; source .env; set +a
   go run ./cmd/bot
   ```

4. Message your bot. With `ALLOWED_USER_ID=0` it ignores you but logs your user ID; put that number in `.env` and restart.

| Variable           | Default                    | Meaning                                  |
|--------------------|----------------------------|------------------------------------------|
| `TELEGRAM_TOKEN`   | (required)                 | bot token from BotFather                 |
| `ALLOWED_USER_ID`  | (required)                 | the only Telegram user the bot answers   |
| `API_URL`          | `http://127.0.0.1:8080`    | where the reading API runs               |
| `TELEGRAM_API_URL` | `https://api.telegram.org` | overridden in tests with a fake server   |

Bot commands:

| Command                     | Example       | Reply                                        |
|-----------------------------|---------------|----------------------------------------------|
| `/progress <book_id>`       | `/progress 1` | `book 1: page 40 of 412 (9.7%), reading`     |
| `/log <book_id> <end_page>` | `/log 1 120`  | `logged book 1: pages 40 to 120 (80 pages)`  |

## API reference

All bodies are JSON. Errors always have the same shape:

```json
{ "error": "validation failed", "fields": { "end_page": "must be greater than or equal to start page" } }
```

`fields` is only present for validation errors (400).

| Method | Path                     | What it does                                                        | Success |
|--------|--------------------------|---------------------------------------------------------------------|---------|
| GET    | `/health`                | checks the database is reachable                                    | 200     |
| POST   | `/books`                 | add a book (`title`, `author`, `total_pages`, optional `edition`)   | 201 + `Location` |
| GET    | `/books`                 | list all books                                                      | 200     |
| GET    | `/books/{id}`            | one book                                                            | 200     |
| PATCH  | `/books/{id}`            | change `status`: `reading`, `completed` or `abandoned`              | 200     |
| POST   | `/books/{id}/sessions`   | log a session: `end_page`, optional `start_page` and `read_at` (RFC 3339) | 201 |
| GET    | `/books/{id}/sessions`   | session history, oldest first                                       | 200     |
| GET    | `/books/{id}/progress`   | current page, pages read, % complete, last read time                | 200     |

Rules worth knowing:

- `start_page` defaults to where the last session ended (0 for a new book), so usually you only send `end_page`.
- Sessions can only be logged on books with status `reading` (otherwise 409).
- `end_page` must be after `start_page` and not past the last page.
- Adding the same title + author + edition twice gives 409.
- Unknown JSON fields are rejected (400), so typos don't silently do nothing.

## Data model

Two tables (see `cmd/api/schema.sql`):

- **books**: `book_id`, `title`, `author`, `edition`, `total_pages`, `status`, `created_at`. Unique on title + author + edition.
- **reading_sessions**: `session_id`, `book_id` (foreign key), `start_page`, `end_page`, `read_at`. Think of start and end as bookmark positions; pages read = end − start.

SQLite runs in WAL mode with foreign keys on and `BEGIN IMMEDIATE` transactions, so concurrent session inserts for the same book can't both read the same "last page".

## Testing

```sh
go test -race ./...
```

- **API**: every test gets its own temporary SQLite database (`t.TempDir()`), and requests go through the real router with `httptest`. Table-driven cases cover each 400/404/409.
- **Client and bot**: run against fake servers (`httptest.NewServer`) standing in for the API and for Telegram, including timeouts, cancellation, and checking the bot token never appears in an error.
- **CI**: GitHub Actions runs `go vet`, a `gofmt` check, and the tests with `-race` on every push and pull request.

## What's next

- Natural-language commands in the bot using LLM tool calling
- Docker Compose to run API + bot together
- Syncing GitHub commit activity (goroutines, context, pagination)
