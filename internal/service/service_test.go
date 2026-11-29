package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
)

func newSvc(t *testing.T) *Service {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Fatal("DATABASE_URL_TEST не задан")
	}
	ctx := context.Background()
	r, err := repo.New(ctx, dsn)
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	t.Cleanup(r.Close)
	if _, err := r.Pool().Exec(ctx, "TRUNCATE tasks RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return New(r)
}

func TestServiceCreateValid(t *testing.T) {
	svc := newSvc(t)
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1,2]}`)}
	if err := svc.Create(context.Background(), in); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if in.ID == "" || in.Status != model.StatusQueued {
		t.Fatalf("bad task: %+v", in)
	}
}

func TestServiceCreateInvalidType(t *testing.T) {
	svc := newSvc(t)
	err := svc.Create(context.Background(), &model.Task{Type: "eval", Payload: json.RawMessage(`{}`)})
	if !errors.Is(err, ErrInvalidType) {
		t.Fatalf("want ErrInvalidType, got %v", err)
	}
}

func TestServiceCreateInvalidPayload(t *testing.T) {
	svc := newSvc(t)
	err := svc.Create(context.Background(), &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[]}`)})
	if !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("want ErrInvalidPayload, got %v", err)
	}
}

func TestServiceCreateMaxAttemptsOutOfRange(t *testing.T) {
	svc := newSvc(t)
	err := svc.Create(context.Background(), &model.Task{
		Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 100,
	})
	if !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("want ErrInvalidPayload, got %v", err)
	}
}

func TestServiceGet(t *testing.T) {
	svc := newSvc(t)
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`)}
	svc.Create(context.Background(), in)
	got, err := svc.Get(context.Background(), in.ID)
	if err != nil || got.ID != in.ID {
		t.Fatalf("Get: %v %+v", err, got)
	}
}

func TestServiceList(t *testing.T) {
	svc := newSvc(t)
	for i := 0; i < 3; i++ {
		svc.Create(context.Background(), &model.Task{
			Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`),
		})
	}
	items, total, err := svc.List(context.Background(), ListFilter{Limit: 10})
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("List: err=%v total=%d len=%d", err, total, len(items))
	}
}

func TestServiceCancel(t *testing.T) {
	svc := newSvc(t)
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`)}
	svc.Create(context.Background(), in)
	got, err := svc.Cancel(context.Background(), in.ID)
	if err != nil || got.Status != model.StatusCancelled {
		t.Fatalf("Cancel: %v %+v", err, got)
	}
}

func TestValidateTextAnalysisTooBig(t *testing.T) {
	big := make([]byte, 1_000_001)
	for i := range big {
		big[i] = 'a'
	}
	payload, _ := json.Marshal(map[string]string{"text": string(big)})
	if err := validateTextAnalysis(payload); err == nil {
		t.Fatal("want error for too big text")
	}
}

func TestValidateSumTooMany(t *testing.T) {
	nums := make([]int, 1001)
	payload, _ := json.Marshal(map[string]any{"numbers": nums})
	if err := validateSum(payload); err == nil {
		t.Fatal("want error for too many numbers")
	}
}

func TestServicePing(t *testing.T) {
	svc := newSvc(t)
	if err := svc.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func TestServiceListNormalizes(t *testing.T) {
	svc := newSvc(t)
	// Limit<=0 → 20, Offset<0 → 0
	_, _, err := svc.List(context.Background(), ListFilter{Limit: -1, Offset: -5})
	if err != nil {
		t.Fatalf("List normalize: %v", err)
	}
}

func TestValidateTextAnalysisInvalidJSON(t *testing.T) {
	if err := validateTextAnalysis(json.RawMessage(`{oops`)); err == nil {
		t.Fatal("want error for invalid json")
	}
}
