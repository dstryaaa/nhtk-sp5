package repo

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
)

func TestListEmpty(t *testing.T) {
	r := newTestRepo(t)
	items, total, err := r.List(context.Background(), "", 10, 0)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("want empty, got total=%d len=%d err=%v", total, len(items), err)
	}
}

func TestListWithFilter(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		r.Create(ctx, &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3})
	}
	items, total, err := r.List(ctx, model.StatusQueued, 10, 0)
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("queued: total=%d len=%d err=%v", total, len(items), err)
	}
	items, total, err = r.List(ctx, model.StatusRunning, 10, 0)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("running: total=%d len=%d err=%v", total, len(items), err)
	}
}

func TestListPagination(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		r.Create(ctx, &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3})
	}
	items, total, err := r.List(ctx, "", 2, 2)
	if err != nil || total != 5 || len(items) != 2 {
		t.Fatalf("page2: total=%d len=%d err=%v", total, len(items), err)
	}
}
