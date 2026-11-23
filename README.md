# Messaging App

A real-time chat app with direct and group conversations, built with a Go backend and a Next.js frontend.

## Features

- Register, log in and log out, with JWT access and refresh tokens stored in HttpOnly cookies
- Direct and group conversations, with members you can add, remove and rename the group for
- Messages with replies, edits, deletion and file attachments (images, video, audio and documents)
- Live updates over WebSockets: new messages, typing indicators, online status and read receipts
- Automatic WebSocket reconnection with backoff
- Server-rendered pages with React Query data hydrated on the client

## Tech stack

| Part | Tools |
|---|---|
| Backend | Go, [Fiber v3](https://gofiber.io), pgx, scany |
| Database | PostgreSQL, [golang-migrate](https://github.com/golang-migrate/migrate) |
| Frontend | Next.js 16, React 19, TanStack Query, Tailwind CSS |
| Auth | Ed25519-signed JWTs (golang-jwt on the server, jose in the Next.js proxy) |
| File storage | Local `uploads/` folder, moving to MinIO object storage |

## Project structure

```
cmd/
  server/                  backend entry point
  backfill-avatar-sizes/   backfills object types and sizes from files on disk
  backfill-object-store/   copies stored files into MinIO
  backup-restore-db/       pg_dump / pg_restore scripts
  minio/                   script to start a MinIO server in Docker
internal/
  config/                  loads settings from .env
  handler/                 HTTP and WebSocket handlers
  middleware/              JWT auth, CORS, logging, WebSocket tickets
  model/                   database, request, response and WebSocket types
  repository/              SQL queries
  router/                  route registration
  service/                 business logic and the WebSocket hub
  test/v1/                 integration tests
migrations/                SQL migrations
utils/                     shared env and database helpers
frontend/                  Next.js app
```

## Getting started

### Prerequisites

- Go 1.26 or later
- Node.js 20 or later
- PostgreSQL
- [golang-migrate CLI](https://github.com/golang-migrate/migrate/tree/master/cmd/migrate)
- `make`
- OpenSSL, to generate the JWT keys
- Docker, only if you want to run MinIO

### 1. Generate the JWT keys

The server signs tokens with an Ed25519 key pair. From the project root:

```sh
openssl genpkey -algorithm ed25519 -out private.pem
openssl pkey -in private.pem -pubout -out public.pem
```

Keep both files in the project root. The frontend reads `../public.pem` from the `frontend` folder to verify tokens. `*.pem` files are git-ignored, so the keys are never committed.

### 2. Configure the backend

Create a `.env` file in the project root:

```env
APP_ENV=development
APP_HOST=localhost
APP_PORT=:3000
DB_URL=postgres://<user>:<password>@localhost:5432/<database>?sslmode=disable

JWT_PRIVATE_KEY_PATH=private.pem
JWT_PUBLIC_KEY_PATH=public.pem
ACCESS_TOKEN_DURATION=15m
REFRESH_TOKEN_DURATION=168h
BCRYPT_COST=12

UPLOAD_DIR=./uploads
ALLOWED_ORIGINS=http://localhost:5000

# Only needed for the MinIO scripts
MINIO_ENDPOINT=localhost:9000
MINIO_ACCESS_KEY_ID=<access key>
MINIO_SECRET_ACCESS_KEY=<secret key>
MINIO_USE_SSL=false
```

`ALLOWED_ORIGINS` is a space-separated list of frontend origins allowed to call the API.

### 3. Set up the database

Create an empty PostgreSQL database, then apply the migrations:

```sh
make migrate-up
```

`make migrate-up n=3` applies only the next three migrations. `make migrate-version` shows the current version.

### 4. Run the backend

```sh
make build
make run
```

The API runs at `http://localhost:3000`, under `/api/v1`.

### 5. Run the frontend

Create `frontend/.env.local`:

```env
NEXT_PUBLIC_SERVER_URL=localhost:3000
NEXT_PUBLIC_HTTP_PROTOCOL=http://
NEXT_PUBLIC_WS_PROTOCOL=ws://
NEXT_PUBLIC_DEFAULT_AVATAR_URL=<filename of the default avatar in uploads/>
```

Then install and start it:

```sh
cd frontend
npm install
npm run dev
```

The app runs at `http://localhost:5000`.

## Testing

Backend integration tests run against a separate database configured in `.env.test` in the project root:

```sh
make test version=v1
```

Frontend checks:

```sh
cd frontend
npm run lint
npm run typecheck
```

## Make commands

| Command | What it does |
|---|---|
| `make` | Format, tidy, build and run the backend |
| `make build` | Build the backend to `bin/app.exe` |
| `make run` | Run the built backend |
| `make test version=v1` | Run the integration tests |
| `make migrate-up` | Apply pending migrations (add `n=<count>` to limit them) |
| `make migrate-down` | Roll back all migrations |
| `make migrate-version` | Show the current migration version |
| `make migrate-force version=<n>` | Mark the database as version `n` after a failed migration |
| `make migrate-create name=<name>` | Create a new pair of migration files |

## Moving to object storage

Uploaded files are moving from the local `uploads/` folder into MinIO. Each file is now tracked in an `objects` table, which attachments and avatars reference by ID.

Migration 11 drops the old file columns that the server code still uses. Until that code is updated, sending attachments and changing avatars won't work.

To migrate an existing database from version 7:

1. Back up the database: create `cmd/backup-restore-db/.env` with `DB_URL`, then run `./backup.sh` from that folder. `./restore.sh` restores the backup.
2. Apply migrations 8 to 10: `make migrate-up n=3`
3. Backfill object types and sizes: `go run ./cmd/backfill-avatar-sizes`
4. Apply migration 11: `make migrate-up n=1`
5. Copy the files into MinIO: `go run ./cmd/backfill-object-store`

Step 3 deletes objects whose file is missing or invalid. Keep the `uploads/` folder until you've checked the files in MinIO.

To start a local MinIO server, create `cmd/minio/.env` with `MINIO_ROOT_USER` and `MINIO_ROOT_PASSWORD`, then run `./create.sh` from `cmd/minio`. The script runs MinIO AIStor and expects a license file at `~/minio/minio.license` and TLS certificates in `~/minio/certs`.
