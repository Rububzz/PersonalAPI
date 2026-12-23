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
  api/                 REST API (package main) + its tests
    migrations/        numbered SQL migrations, embedded, tracked with PRAGMA user_version
  bot/                 Telegram bot: slash commands + LLM tool calling (Groq)
  backup/              one-shot backup: VACUUM INTO + integrity check + keep newest N
internal/
  apiclient/           HTTP client used by the bot
deploy/launchd/        macOS LaunchAgents for the API, the bot and the nightly backup
.github/workflows/     CI: vet, gofmt, tests with -race
```

## Running it

Requires Go 1.26+.

### 1. The API

```sh
go run ./cmd/api
# listening on 127.0.0.1:8080; creates reading.db and applies any new migrations on start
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
2. Put the settings in a `.env` file in the project root (it is git-ignored; never commit the token).
   The bot reads this file itself on start; variables already set in the environment win over it:

   ```sh
   TELEGRAM_TOKEN=123456:ABC...
   ALLOWED_USER_ID=0
   ```

3. Start the API (step 1), then in a second terminal:

   ```sh
   go run ./cmd/bot
   ```

4. Message your bot. With `ALLOWED_USER_ID=0` it ignores you but logs your user ID; put that number in `.env` and restart.

| Variable           | Default                    | Meaning                                  |
|--------------------|----------------------------|------------------------------------------|
| `TELEGRAM_TOKEN`   | (required)                 | bot token from BotFather                 |
| `ALLOWED_USER_ID`  | (required)                 | the only Telegram user the bot answers   |
| `API_URL`          | `http://127.0.0.1:8080`    | where the reading API runs               |
| `TELEGRAM_API_URL` | `https://api.telegram.org` | overridden in tests with a fake server   |
| `LLM_API_KEY`      | (empty = AI off)           | Groq API key for plain-English messages  |
| `LLM_BASE_URL`     | `https://api.groq.com/openai/v1` | any OpenAI-compatible endpoint     |
| `LLM_MODEL`        | `openai/gpt-oss-120b`      | model used for tool calling              |

Bot commands:

| Command                     | Example       | Reply                                        |
|-----------------------------|---------------|----------------------------------------------|
| `/progress <book_id>`       | `/progress 1` | `book 1: page 40 of 412 (9.7%), reading`     |
| `/log <book_id> <end_page>` | `/log 1 120`  | `logged book 1: pages 40 to 120 (80 pages)`  |
| `/addbook <title> \| <author> \| <pages> [\| <edition>]` | `/addbook Dune \| Frank Herbert \| 412` | `added "Dune" by Frank Herbert as book 3 (412 pages)` |

Anything that isn't a slash command goes to the LLM (when `LLM_API_KEY` is set), which can call
`list_books`, `get_progress`, `log_session` and `create_book`: "how far am I in Dune?",
"I read Dune up to page 150". A logged session uses the time the Telegram message was *sent*,
so messages sent while the Mac was asleep keep their real time.

### 3. Backups

```sh
go run ./cmd/backup
# backups/reading-2026-12-23T030000Z.db  (UTC timestamp; keeps the newest 7)
```

| Variable      | Default      | Meaning                      |
|---------------|--------------|------------------------------|
| `DB_PATH`     | `reading.db` | database to back up          |
| `BACKUP_DIR`  | `backups`    | where copies go              |
| `BACKUP_KEEP` | `7`          | how many copies to keep      |

`VACUUM INTO` makes a consistent copy while the API keeps running; each copy is checked with
`PRAGMA integrity_check`. To restore: stop the API, copy a backup over `reading.db`, delete
`reading.db-wal`/`reading.db-shm` if present, start the API.

## Running as services (macOS)

The API and bot run as LaunchAgents: started at login, restarted within ~10 s if they exit, and stopped
gracefully with SIGTERM. The backup runs daily at 03:00 (or on wake, if the Mac was asleep).

```sh
go build -o bin/api ./cmd/api && go build -o bin/bot ./cmd/bot && go build -o bin/backup ./cmd/backup
cp deploy/launchd/*.plist ~/Library/LaunchAgents/
for job in api bot backup; do
  launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.rubz.personal-api.$job.plist
done
```

| Task | Command |
|---|---|
| Status | `launchctl print gui/$(id -u)/com.rubz.personal-api.bot` |
| Restart after a rebuild | `launchctl kickstart -k gui/$(id -u)/com.rubz.personal-api.bot` |
| Run the backup now | `launchctl kickstart gui/$(id -u)/com.rubz.personal-api.backup` |
| Remove | `launchctl bootout gui/$(id -u)/com.rubz.personal-api.bot` |
| Logs | `tail -f ~/Library/Logs/personal-api-bot.log` (also `-api`, `-backup`) |

Notes:
- The plists contain absolute paths to this folder. After editing one: `bootout`, copy, `bootstrap`.
- Logs live on the internal disk: launchd can't create files on an external volume (exit 78, `EX_CONFIG`).
- No shell wrappers: macOS blocks `/bin/sh` from the external volume, so the bot loads `.env` itself.
- Secrets stay in `.env` (`chmod 600`), never in a plist. The API listens on 127.0.0.1 only.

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

- Daily schedule and reminders from the bot
- Syncing GitHub commit activity (goroutines, context, pagination)
