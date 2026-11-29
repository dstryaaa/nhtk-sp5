package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/dstryaaa/nhtk-sp5/internal/repo"
	"github.com/dstryaaa/nhtk-sp5/internal/service"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Fatal("DATABASE_URL_TEST не задан: запусти через ./run_tests.sh")
	}
	ctx := context.Background()
	r, err := repo.New(ctx, dsn)
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	t.Cleanup(r.Close)
	if err := r.Truncate(ctx); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return NewRouter(service.New(r))
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		buf = b
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateAndGet(t *testing.T) {
	h := newTestServer(t)

	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type":    "sum",
		"payload": map[string]any{"numbers": []int{1, 2, 3}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", rec.Code, rec.Body)
	}
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("нет id в ответе")
	}

	rec = doJSON(t, h, "GET", "/api/tasks/"+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if st := created["status"]; st != "Queued" {
		t.Fatalf("want Queued, got %v", st)
	}
}

func TestCreateBadType(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type":    "rm_rf",
		"payload": map[string]any{},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d: %s", rec.Code, rec.Body)
	}
}

func TestCreateBadPayload(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type":    "sum",
		"payload": map[string]any{"numbers": []int{}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for empty numbers, got %d", rec.Code)
	}
}

func TestCreateInvalidJSON(t *testing.T) {
	h := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/tasks", bytes.NewReader([]byte(`{oops`)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestGetNotFound(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "GET", "/api/tasks/00000000-0000-0000-0000-000000000000", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", rec.Code)
	}
}

func TestListPaginationAndFilter(t *testing.T) {
	h := newTestServer(t)
	for i := 0; i < 5; i++ {
		doJSON(t, h, "POST", "/api/tasks", map[string]any{
			"type":    "sum",
			"payload": map[string]any{"numbers": []int{i}},
		})
	}
	doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type":    "text_analysis",
		"payload": map[string]any{"text": "hello world"},
	})

	rec := doJSON(t, h, "GET", "/api/tasks?limit=2&offset=0", nil)
	var page struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 2 || page.Total != 6 {
		t.Fatalf("want 2 items / total 6, got %d / %d", len(page.Items), page.Total)
	}

	rec = doJSON(t, h, "GET", "/api/tasks?status=running", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("filter running: want 200, got %d", rec.Code)
	}

	rec = doJSON(t, h, "GET", "/api/tasks?status=bogus", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad filter: want 400, got %d", rec.Code)
	}
}

func TestListStatusFilterActuallyFilters(t *testing.T) {
	h := newTestServer(t)

	// 2 Queued
	for i := 0; i < 2; i++ {
		doJSON(t, h, "POST", "/api/tasks", map[string]any{
			"type": "sum", "payload": map[string]any{"numbers": []int{i}},
		})
	}

	// 1 Running — симулируем напрямую через SQL (воркеров ещё нет).
	dsn := os.Getenv("DATABASE_URL_TEST")
	r, err := repo.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	t.Cleanup(r.Close)
	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type": "sum", "payload": map[string]any{"numbers": []int{9}},
	})
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	if _, err := r.Pool().Exec(context.Background(),
		`UPDATE tasks SET status='Running', locked_by='test', locked_until=now()+interval '60s' WHERE id=$1`,
		created["id"]); err != nil {
		t.Fatalf("simulate running: %v", err)
	}

	// Фильтр должен вернуть РОВНО 1 Running.
	rec = doJSON(t, h, "GET", "/api/tasks?status=running", nil)
	var page struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &page)
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("want 1 running (items+total), got items=%d total=%d", len(page.Items), page.Total)
	}
	if page.Items[0]["status"] != "Running" {
		t.Fatalf("want Running, got %v", page.Items[0]["status"])
	}
}

func TestHealthOK(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "GET", "/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}
}

func TestInvalidUUID(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "GET", "/api/tasks/not-a-uuid", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestCancelViaHTTP(t *testing.T) {
	h := newTestServer(t)

	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type": "sum", "payload": map[string]any{"numbers": []int{1}},
	})
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	id := created["id"].(string)

	rec = doJSON(t, h, "POST", "/api/tasks/"+id+"/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body)
	}

	// повтор — идемпотентно 200
	rec = doJSON(t, h, "POST", "/api/tasks/"+id+"/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent cancel: want 200, got %d", rec.Code)
	}

	// несуществующий
	rec = doJSON(t, h, "POST", "/api/tasks/00000000-0000-0000-0000-000000000000/cancel", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", rec.Code)
	}
}

func TestCancelRunningConflict(t *testing.T) {
	h := newTestServer(t)
	rec := doJSON(t, h, "POST", "/api/tasks", map[string]any{
		"type": "sum", "payload": map[string]any{"numbers": []int{1}},
	})
	var created map[string]any
	json.Unmarshal(rec.Body.Bytes(), &created)
	id := created["id"].(string)

	// симулируем Running
	dsn := os.Getenv("DATABASE_URL_TEST")
	r, _ := repo.New(context.Background(), dsn)
	t.Cleanup(r.Close)
	r.Pool().Exec(context.Background(),
		`UPDATE tasks SET status='Running', locked_by='w', locked_until=now()+interval '1m' WHERE id=$1`, id)

	rec = doJSON(t, h, "POST", "/api/tasks/"+id+"/cancel", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("want 409, got %d: %s", rec.Code, rec.Body)
	}
}
