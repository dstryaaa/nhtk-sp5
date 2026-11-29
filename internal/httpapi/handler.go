package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
	"github.com/dstryaaa/nhtk-sp5/internal/service"
	"github.com/go-chi/chi/v5"
)

type Server struct {
	svc *service.Service
}

func NewRouter(svc *service.Service) chi.Router {
	s := &Server{svc: svc}
	r := chi.NewRouter()
	r.Post("/api/tasks", s.handleCreate)
	r.Get("/api/tasks/{id}", s.handleGet)
	r.Get("/api/tasks", s.handleList)
	r.Post("/api/tasks/{id}/cancel", s.handleCancel)
	r.Get("/health", s.handleHealth)
	return r
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, code, message string, status int) {
	var b errorBody
	b.Error.Code = code
	b.Error.Message = message
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(b); err != nil {
		log.Println("write error body:", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Println("write body:", err)
	}
}

// ---------- POST /api/tasks ----------

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20)) // 2 MB
	if err != nil {
		writeError(w, "invalid_request", "не удалось прочитать тело", http.StatusBadRequest)
		return
	}
	var req struct {
		Type        string          `json:"type"`
		Payload     json.RawMessage `json:"payload"`
		MaxAttempts int             `json:"max_attempts"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, "invalid_json", "тело не является корректным JSON", http.StatusBadRequest)
		return
	}
	t := &model.Task{Type: req.Type, Payload: req.Payload, MaxAttempts: req.MaxAttempts}
	if err := s.svc.Create(r.Context(), t); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidType), errors.Is(err, service.ErrInvalidPayload):
			writeError(w, "invalid_task", err.Error(), http.StatusBadRequest)
		default:
			log.Println("create:", err)
			writeError(w, "internal", "внутренняя ошибка", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// ---------- GET /api/tasks/{id} ----------

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, "invalid_id", "id должен быть UUID", http.StatusBadRequest)
		return
	}
	t, err := s.svc.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, "task_not_found", "задача не найдена", http.StatusNotFound)
			return
		}
		log.Println("get:", err)
		writeError(w, "internal", "внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// ---------- GET /api/tasks ----------

const (
	defaultLimit = 20
	maxLimit     = 100
)

// parsePaging читает limit/offset из query.
// Возвращает нормализованные значения либо ошибку валидации.
func parsePaging(q map[string][]string) (limit, offset int, errMsg string) {
	limit, offset = defaultLimit, 0

	if v := first(q, "limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, 0, "limit должен быть целым числом"
		}
		if n < 1 || n > maxLimit {
			return 0, 0, "limit должен быть в диапазоне 1..100"
		}
		limit = n
	}
	if v := first(q, "offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, 0, "offset должен быть целым числом"
		}
		if n < 0 {
			return 0, 0, "offset не может быть отрицательным"
		}
		offset = n
	}
	return limit, offset, ""
}

func first(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	limit, offset, perr := parsePaging(q)
	if perr != "" {
		writeError(w, "invalid_paging", perr, http.StatusBadRequest)
		return
	}

	// Нормализуем статус ОДИН раз. "running" → "Running". Неизвестный → 400.
	// Никакого затенения переменной — фильтр реально доходит до SQL.
	var status model.Status
	if raw := first(q, "status"); raw != "" {
		norm := strings.ToUpper(raw[:1]) + strings.ToLower(raw[1:])
		switch model.Status(norm) {
		case model.StatusQueued, model.StatusRunning, model.StatusSucceeded,
			model.StatusFailed, model.StatusCancelled:
			status = model.Status(norm)
		default:
			writeError(w, "invalid_status", "недопустимый фильтр status", http.StatusBadRequest)
			return
		}
	}

	f := service.ListFilter{Status: status, Limit: limit, Offset: offset}
	items, total, err := s.svc.List(r.Context(), f)
	if err != nil {
		log.Println("list:", err)
		writeError(w, "internal", "внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	if items == nil {
		items = []*model.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, "invalid_id", "id должен быть UUID", http.StatusBadRequest)
		return
	}
	t, err := s.svc.Cancel(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrNotFound):
			writeError(w, "task_not_found", "задача не найдена", http.StatusNotFound)
		case errors.Is(err, repo.ErrNotCancellable):
			writeError(w, "not_cancellable", err.Error(), http.StatusConflict)
		default:
			log.Println("cancel:", err)
			writeError(w, "internal", "внутренняя ошибка", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.svc.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "unhealthy",
			"db":     "down",
			"error":  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"db":     "up",
	})
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
