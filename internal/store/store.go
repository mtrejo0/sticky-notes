package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moisestrejo/go-postgres-crud/internal/models"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrUnauthorized  = errors.New("unauthorized")
	ErrForbidden     = errors.New("forbidden")
	ErrInvalidAuth   = errors.New("invalid credentials")
)

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 5

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) Migrate(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat migration path: %w", err)
	}

	var files []string
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return fmt.Errorf("read migrations: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
				continue
			}
			files = append(files, filepath.Join(path, entry.Name()))
		}
		sort.Strings(files)
	} else {
		files = []string{path}
	}

	_, err = s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`)
	if err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	for _, file := range files {
		name := filepath.Base(file)
		var exists bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE filename = $1)`, name).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if exists {
			continue
		}

		sqlBytes, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("run migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (filename) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateUser(ctx context.Context, username, password string) (models.User, error) {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 32 {
		return models.User{}, fmt.Errorf("%w: username must be 3-32 characters", ErrInvalidAuth)
	}
	if len(password) < 6 {
		return models.User{}, fmt.Errorf("%w: password must be at least 6 characters", ErrInvalidAuth)
	}
	for _, r := range username {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return models.User{}, fmt.Errorf("%w: username may only use letters, numbers, _ and -", ErrInvalidAuth)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return models.User{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return models.User{}, err
	}
	defer tx.Rollback(ctx)

	var user models.User
	err = tx.QueryRow(ctx, `
		INSERT INTO users (username, password_hash)
		VALUES ($1, $2)
		RETURNING id, username, created_at
	`, username, string(hash)).Scan(&user.ID, &user.Username, &user.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			return models.User{}, ErrConflict
		}
		return models.User{}, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO spaces (name, kind, owner_id)
		VALUES ($1, 'personal', $2)
	`, user.Username+"'s space", user.ID)
	if err != nil {
		return models.User{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (s *Store) Authenticate(ctx context.Context, username, password string) (models.User, error) {
	var user models.User
	var hash string
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, created_at
		FROM users
		WHERE lower(username) = lower($1)
	`, strings.TrimSpace(username)).Scan(&user.ID, &user.Username, &hash, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.User{}, ErrInvalidAuth
	}
	if err != nil {
		return models.User{}, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return models.User{}, ErrInvalidAuth
	}
	_, _ = s.EnsurePersonalSpace(ctx, user)
	return user, nil
}

func (s *Store) CreateSession(ctx context.Context, userID int64, token string, ttl time.Duration) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (token, user_id, expires_at)
		VALUES ($1, $2, $3)
	`, token, userID, time.Now().UTC().Add(ttl))
	return err
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token = $1`, token)
	return err
}

func (s *Store) UserBySession(ctx context.Context, token string) (models.User, error) {
	if token == "" {
		return models.User{}, ErrUnauthorized
	}
	var user models.User
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.username, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token = $1 AND s.expires_at > NOW()
	`, token).Scan(&user.ID, &user.Username, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.User{}, ErrUnauthorized
	}
	return user, err
}

func (s *Store) EnsurePersonalSpace(ctx context.Context, user models.User) (models.Space, error) {
	var space models.Space
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.name, s.kind, s.owner_id, u.username, s.created_at
		FROM spaces s
		JOIN users u ON u.id = s.owner_id
		WHERE s.owner_id = $1 AND s.kind = 'personal'
	`, user.ID).Scan(&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.OwnerName, &space.CreatedAt)
	if err == nil {
		return space, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return models.Space{}, err
	}

	err = s.pool.QueryRow(ctx, `
		INSERT INTO spaces (name, kind, owner_id)
		VALUES ($1, 'personal', $2)
		RETURNING id, name, kind, owner_id, $3, created_at
	`, user.Username+"'s space", user.ID, user.Username).Scan(
		&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.OwnerName, &space.CreatedAt,
	)
	return space, err
}

func (s *Store) ListMySpaces(ctx context.Context, userID int64) ([]models.Space, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, s.kind, s.owner_id, u.username, s.created_at
		FROM spaces s
		JOIN users u ON u.id = s.owner_id
		WHERE s.owner_id = $1
		ORDER BY CASE WHEN s.kind = 'personal' THEN 0 ELSE 1 END, lower(s.name)
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	spaces := make([]models.Space, 0)
	for rows.Next() {
		var space models.Space
		if err := rows.Scan(&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.OwnerName, &space.CreatedAt); err != nil {
			return nil, err
		}
		spaces = append(spaces, space)
	}
	return spaces, rows.Err()
}

func (s *Store) SearchPublicSpaces(ctx context.Context, query string) ([]models.Space, error) {
	query = strings.TrimSpace(query)
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, s.kind, s.owner_id, u.username, s.created_at
		FROM spaces s
		JOIN users u ON u.id = s.owner_id
		WHERE s.kind = 'public'
		  AND ($1 = '' OR s.name ILIKE '%' || $1 || '%' OR u.username ILIKE '%' || $1 || '%')
		ORDER BY lower(s.name)
		LIMIT 50
	`, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	spaces := make([]models.Space, 0)
	for rows.Next() {
		var space models.Space
		if err := rows.Scan(&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.OwnerName, &space.CreatedAt); err != nil {
			return nil, err
		}
		spaces = append(spaces, space)
	}
	return spaces, rows.Err()
}

func (s *Store) CreatePublicSpace(ctx context.Context, userID int64, name string) (models.Space, error) {
	name = strings.TrimSpace(name)
	if len(name) < 2 || len(name) > 64 {
		return models.Space{}, fmt.Errorf("%w: space name must be 2-64 characters", ErrInvalidAuth)
	}

	var space models.Space
	err := s.pool.QueryRow(ctx, `
		INSERT INTO spaces (name, kind, owner_id)
		VALUES ($1, 'public', $2)
		RETURNING id, name, kind, owner_id, created_at
	`, name, userID).Scan(&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.CreatedAt)
	if err != nil {
		return models.Space{}, err
	}
	return s.GetSpace(ctx, space.ID)
}

func (s *Store) GetSpace(ctx context.Context, id int64) (models.Space, error) {
	var space models.Space
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.name, s.kind, s.owner_id, u.username, s.created_at
		FROM spaces s
		JOIN users u ON u.id = s.owner_id
		WHERE s.id = $1
	`, id).Scan(&space.ID, &space.Name, &space.Kind, &space.OwnerID, &space.OwnerName, &space.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.Space{}, ErrNotFound
	}
	return space, err
}

func (s *Store) CanAccessSpace(space models.Space, userID int64) bool {
	if space.Kind == "public" {
		return true
	}
	return space.OwnerID == userID
}

func (s *Store) ListNotes(ctx context.Context, spaceID, userID int64) ([]models.Note, error) {
	space, err := s.GetSpace(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	if !s.CanAccessSpace(space, userID) {
		return nil, ErrForbidden
	}

	rows, err := s.pool.Query(ctx, `
		SELECT n.id, n.space_id, n.user_id, u.username, n.text, n.x, n.y, n.color, n.created_at, n.updated_at
		FROM notes n
		JOIN users u ON u.id = n.user_id
		WHERE n.space_id = $1
		ORDER BY n.id
	`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	notes := make([]models.Note, 0)
	for rows.Next() {
		var note models.Note
		if err := rows.Scan(
			&note.ID, &note.SpaceID, &note.UserID, &note.Username, &note.Text, &note.X, &note.Y, &note.Color, &note.CreatedAt, &note.UpdatedAt,
		); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (s *Store) GetNote(ctx context.Context, id int64) (models.Note, error) {
	var note models.Note
	err := s.pool.QueryRow(ctx, `
		SELECT n.id, n.space_id, n.user_id, u.username, n.text, n.x, n.y, n.color, n.created_at, n.updated_at
		FROM notes n
		JOIN users u ON u.id = n.user_id
		WHERE n.id = $1
	`, id).Scan(
		&note.ID, &note.SpaceID, &note.UserID, &note.Username, &note.Text, &note.X, &note.Y, &note.Color, &note.CreatedAt, &note.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.Note{}, ErrNotFound
	}
	return note, err
}

func (s *Store) CreateNote(ctx context.Context, userID int64, req models.CreateNoteRequest) (models.Note, error) {
	space, err := s.GetSpace(ctx, req.SpaceID)
	if err != nil {
		return models.Note{}, err
	}
	if !s.CanAccessSpace(space, userID) {
		return models.Note{}, ErrForbidden
	}

	color := req.Color
	if color == "" {
		color = "#ffe566"
	}
	var noteID int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO notes (space_id, user_id, text, x, y, color)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, req.SpaceID, userID, req.Text, req.X, req.Y, color).Scan(&noteID)
	if err != nil {
		return models.Note{}, err
	}
	return s.GetNote(ctx, noteID)
}

func (s *Store) UpdateNote(ctx context.Context, id, userID int64, req models.UpdateNoteRequest) (models.Note, error) {
	current, err := s.GetNote(ctx, id)
	if err != nil {
		return models.Note{}, err
	}
	space, err := s.GetSpace(ctx, current.SpaceID)
	if err != nil {
		return models.Note{}, err
	}
	if !s.CanAccessSpace(space, userID) {
		return models.Note{}, ErrForbidden
	}
	if current.UserID != userID {
		return models.Note{}, ErrForbidden
	}

	text := current.Text
	x := current.X
	y := current.Y
	color := current.Color
	if req.Text != nil {
		text = *req.Text
	}
	if req.X != nil {
		x = *req.X
	}
	if req.Y != nil {
		y = *req.Y
	}
	if req.Color != nil && *req.Color != "" {
		color = *req.Color
	}

	_, err = s.pool.Exec(ctx, `
		UPDATE notes
		SET text = $2, x = $3, y = $4, color = $5, updated_at = $6
		WHERE id = $1 AND user_id = $7
	`, id, text, x, y, color, time.Now().UTC(), userID)
	if err != nil {
		return models.Note{}, err
	}
	return s.GetNote(ctx, id)
}

func (s *Store) DeleteNote(ctx context.Context, id, userID int64) error {
	current, err := s.GetNote(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	space, err := s.GetSpace(ctx, current.SpaceID)
	if err != nil {
		return err
	}
	if !s.CanAccessSpace(space, userID) {
		return ErrForbidden
	}
	if current.UserID != userID {
		return ErrForbidden
	}

	tag, err := s.pool.Exec(ctx, `DELETE FROM notes WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

