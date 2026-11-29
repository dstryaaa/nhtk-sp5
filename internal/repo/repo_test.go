package repo

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
)

func newTestRepo(t *testing.T) *Repo {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Fatal("DATABASE_URL_TEST не задан: запусти через ./run_tests.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	r, err := New(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	t.Cleanup(r.Close)

	if err := r.Truncate(ctx); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	return r
}

func TestCreateAndGet(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	in := &model.Task{
		Type:        "sum",
		Payload:     json.RawMessage(`{"numbers":[1,2,3]}`),
		MaxAttempts: 3,
	}
	if err := r.Create(ctx, in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if in.ID == "" || in.Status != model.StatusQueued {
		t.Fatalf("unexpected after create: %+v", in)
	}

	got, err := r.GetByID(ctx, in.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Type != "sum" || got.MaxAttempts != 3 {
		t.Fatalf("mismatch: %+v", got)
	}
	if got.CreatedAt.IsZero() || got.RunAt.IsZero() {
		t.Fatal("created_at/run_at должны быть заполнены БД")
	}
}

func TestGetNotFound(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := r.GetByID(ctx, "00000000-0000-0000-0000-000000000000")
	if err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateDefaultMaxAttempts(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	in := &model.Task{Type: "text_analysis", Payload: json.RawMessage(`{"text":"hi"}`)}
	if err := r.Create(ctx, in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if in.MaxAttempts != 3 {
		t.Fatalf("want default 3, got %d", in.MaxAttempts)
	}
	_ = time.Now
}

func TestRepoPing(t *testing.T) {
	r := newTestRepo(t)
	if err := r.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}
