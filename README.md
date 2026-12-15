# Sticky Notes

Go + Postgres sticky-note boards with accounts, personal spaces, and searchable public spaces.

## Live demo

http://159.89.43.134

## Features

- Register / log in (session cookie)
- Personal space per account
- Create and search public spaces
- Drag, edit, and layer your notes
- Relative timestamps on notes

## Run locally

```bash
docker compose up -d
cp .env.example .env
go run ./cmd/server
```

Open [http://localhost:8080](http://localhost:8080).

## Environment

Copy `.env.example` for local defaults. Do not commit real production secrets.

| Variable | Default | Description |
|----------|---------|-------------|
| `DATABASE_URL` | local docker Postgres | Postgres connection string |
| `ADDR` | `:8080` | HTTP listen address |
| `STATIC_DIR` | `web` | Static frontend directory |
| `MIGRATION_PATH` | `migrations` | SQL migrations folder |

## API overview

Auth:

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/auth/register` | create account |
| POST | `/api/auth/login` | log in |
| POST | `/api/auth/logout` | log out |
| GET | `/api/auth/me` | current user |

Spaces:

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/spaces` | your spaces |
| GET | `/api/spaces/search?q=` | search public spaces |
| POST | `/api/spaces` | create public space |
| GET | `/api/spaces/{id}` | get space |

Notes:

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/notes?space_id=` | list notes in a space |
| POST | `/api/notes` | create note |
| PUT | `/api/notes/{id}` | update your note |
| DELETE | `/api/notes/{id}` | delete your note |


<img width="1728" height="994" alt="Screenshot 2026-12-14 at 10 34 21 PM" src="https://github.com/user-attachments/assets/96b0a0e6-3fd1-4c50-b544-362cd9105821" />

