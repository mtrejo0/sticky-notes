package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/moisestrejo/go-postgres-crud/internal/models"
	"github.com/moisestrejo/go-postgres-crud/internal/store"
)

const (
	sessionCookie = "sticky_session"
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const userKey ctxKey = 1

type Server struct {
	store     *store.Store
	staticDir string
}

func NewServer(s *store.Store, staticDir string) *Server {
	return &Server{store: s, staticDir: staticDir}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)

	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/auth/me", s.handleMe)

	mux.Handle("GET /api/spaces", s.requireAuth(http.HandlerFunc(s.handleListSpaces)))
	mux.Handle("GET /api/spaces/search", s.requireAuth(http.HandlerFunc(s.handleSearchSpaces)))
	mux.Handle("POST /api/spaces", s.requireAuth(http.HandlerFunc(s.handleCreateSpace)))
	mux.Handle("GET /api/spaces/{id}", s.requireAuth(http.HandlerFunc(s.handleGetSpace)))

	mux.Handle("GET /api/notes", s.requireAuth(http.HandlerFunc(s.handleListNotes)))
	mux.Handle("POST /api/notes", s.requireAuth(http.HandlerFunc(s.handleCreateNote)))
	mux.Handle("GET /api/notes/{id}", s.requireAuth(http.HandlerFunc(s.handleGetNote)))
	mux.Handle("PUT /api/notes/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateNote)))
	mux.Handle("DELETE /api/notes/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteNote)))

	mux.Handle("/", http.FileServer(http.Dir(s.staticDir)))
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req models.AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	user, err := s.store.CreateUser(r.Context(), req.Username, req.Password)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "username already taken")
		return
	}
	if errors.Is(err, store.ErrInvalidAuth) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.issueSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req models.AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	user, err := s.store.Authenticate(r.Context(), req.Username, req.Password)
	if errors.Is(err, store.ErrInvalidAuth) {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.issueSession(w, r, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.store.DeleteSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, err := s.currentUser(r)
	if errors.Is(err, store.ErrUnauthorized) {
		writeError(w, http.StatusUnauthorized, "not logged in")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleListSpaces(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if _, err := s.store.EnsurePersonalSpace(r.Context(), user); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	spaces, err := s.store.ListMySpaces(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, spaces)
}

func (s *Server) handleSearchSpaces(w http.ResponseWriter, r *http.Request) {
	spaces, err := s.store.SearchPublicSpaces(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, spaces)
}

func (s *Server) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var req models.CreateSpaceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	space, err := s.store.CreatePublicSpace(r.Context(), user.ID, req.Name)
	if errors.Is(err, store.ErrInvalidAuth) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, space)
}

func (s *Server) handleGetSpace(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	space, err := s.store.GetSpace(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "space not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !s.store.CanAccessSpace(space, user.ID) {
		writeError(w, http.StatusForbidden, "private space")
		return
	}
	writeJSON(w, http.StatusOK, space)
}

func (s *Server) handleListNotes(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	spaceID, err := strconv.ParseInt(r.URL.Query().Get("space_id"), 10, 64)
	if err != nil || spaceID < 1 {
		writeError(w, http.StatusBadRequest, "space_id is required")
		return
	}

	notes, err := s.store.ListNotes(r.Context(), spaceID, user.ID)
	if errors.Is(err, store.ErrForbidden) {
		writeError(w, http.StatusForbidden, "private space")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "space not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, notes)
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var req models.CreateNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.SpaceID < 1 {
		writeError(w, http.StatusBadRequest, "space_id is required")
		return
	}

	note, err := s.store.CreateNote(r.Context(), user.ID, req)
	if errors.Is(err, store.ErrForbidden) {
		writeError(w, http.StatusForbidden, "private space")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "space not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id, ok := parseID(w, r)
	if !ok {
		return
	}

	note, err := s.store.GetNote(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "note not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	space, err := s.store.GetSpace(r.Context(), note.SpaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !s.store.CanAccessSpace(space, user.ID) {
		writeError(w, http.StatusForbidden, "private space")
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id, ok := parseID(w, r)
	if !ok {
		return
	}

	var req models.UpdateNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	note, err := s.store.UpdateNote(r.Context(), id, user.ID, req)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "note not found")
		return
	}
	if errors.Is(err, store.ErrForbidden) {
		writeError(w, http.StatusForbidden, "you can only edit your own notes")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id, ok := parseID(w, r)
	if !ok {
		return
	}

	err := s.store.DeleteNote(r.Context(), id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "note not found")
		return
	}
	if errors.Is(err, store.ErrForbidden) {
		writeError(w, http.StatusForbidden, "you can only delete your own notes")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := s.currentUser(r)
		if errors.Is(err, store.ErrUnauthorized) {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, user)))
	})
}

func (s *Server) currentUser(r *http.Request) (models.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return models.User{}, store.ErrUnauthorized
	}
	return s.store.UserBySession(r.Context(), c.Value)
}

func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, err := randomToken(32)
	if err != nil {
		return err
	}
	if err := s.store.CreateSession(r.Context(), userID, token, sessionTTL); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
		Expires:  time.Now().UTC().Add(sessionTTL),
	})
	return nil
}

func userFrom(ctx context.Context) models.User {
	user, _ := ctx.Value(userKey).(models.User)
	return user
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func parseID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
