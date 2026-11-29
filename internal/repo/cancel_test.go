package repo

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
)

func TestCancelQueued(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`)}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}

	got, err := r.Cancel(ctx, in.ID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got.Status != model.StatusCancelled {
		t.Fatalf("want Cancelled, got %s", got.Status)
	}
}

func TestCancelNotFound(t *testing.T) {
	r := newTestRepo(t)
	_, err := r.Cancel(context.Background(), "00000000-0000-0000-0000-000000000000")
	if err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCancelIdempotent(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// первая отмена — успех
	if _, err := r.Cancel(ctx, in.ID); err != nil {
		t.Fatalf("first Cancel: %v", err)
	}
	// вторая отмена — тоже успех (идемпотентность), статус тот же
	got, err := r.Cancel(ctx, in.ID)
	if err != nil {
		t.Fatalf("second Cancel must be idempotent, got err: %v", err)
	}
	if got.Status != model.StatusCancelled {
		t.Fatalf("want Cancelled, got %s", got.Status)
	}
}

func TestCancelRunningForbidden(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// имитируем захват воркером напрямую через SQL (воркеров ещё нет):
	if _, err := r.Pool().Exec(ctx,
		`UPDATE tasks SET status='Running', locked_by='w1', locked_until=now()+interval '60s' WHERE id=$1`,
		in.ID); err != nil {
		t.Fatalf("simulate claim: %v", err)
	}

	got, err := r.Cancel(ctx, in.ID)
	if !errors.Is(err, ErrNotCancellable) { // внутри пакета repo просто ErrNotCancellable
		t.Fatalf("want ErrNotCancellable for Running, got %v", err)
	}
	if got == nil || got.Status != model.StatusRunning {
		t.Fatalf("want task back with status Running, got %+v", got)
	}
}
