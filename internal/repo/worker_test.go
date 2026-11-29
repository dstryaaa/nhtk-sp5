package repo

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
)

func TestClaimQueued(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := r.Claim(ctx, "w1", 30*time.Second)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if got.ID != in.ID || got.Status != model.StatusRunning || got.LockedBy == nil || *got.LockedBy != "w1" {
		t.Fatalf("bad claim: %+v", got)
	}
}

func TestClaimEmpty(t *testing.T) {
	r := newTestRepo(t)
	_, err := r.Claim(context.Background(), "w1", 30*time.Second)
	if !errors.Is(err, ErrNoTask) {
		t.Fatalf("want ErrNoTask, got %v", err)
	}
}

func TestClaimNotDouble(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	w1, err := r.Claim(ctx, "w1", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// второй worker не должен получить ту же задачу
	_, err = r.Claim(ctx, "w2", 30*time.Second)
	if !errors.Is(err, ErrNoTask) {
		t.Fatalf("want ErrNoTask for second claim, got %v (task=%v)", err, w1)
	}
}

func TestClaimRespectsRunAt(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	// сдвигаем run_at в будущее
	if _, err := r.Pool().Exec(ctx, `UPDATE tasks SET run_at=now()+interval '1 hour' WHERE id=$1`, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Claim(ctx, "w1", 30*time.Second); !errors.Is(err, ErrNoTask) {
		t.Fatalf("want ErrNoTask (run_at future), got %v", err)
	}
}

func TestComplete(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Claim(ctx, "w1", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	ok, err := r.Complete(ctx, in.ID, "w1", json.RawMessage(`{"sum":1}`))
	if err != nil || !ok {
		t.Fatalf("Complete: ok=%v err=%v", ok, err)
	}
	got, _ := r.GetByID(ctx, in.ID)
	if got.Status != model.StatusSucceeded || string(got.Result) != `{"sum": 1}` {
		t.Fatalf("bad result: %+v result=%s", got, got.Result)
	}
}

func TestCompleteWrongWorker(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	r.Create(ctx, in)
	r.Claim(ctx, "w1", 30*time.Second)
	ok, err := r.Complete(ctx, in.ID, "w2", json.RawMessage(`{"sum":1}`)) // чужой worker
	if err != nil || ok {
		t.Fatalf("want ok=false, got ok=%v err=%v", ok, err)
	}
}

func TestFailRetry(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	r.Create(ctx, in)
	r.Claim(ctx, "w1", 30*time.Second)
	ok, err := r.Fail(ctx, in.ID, "w1", errors.New("boom"), 5*time.Second)
	if err != nil || !ok {
		t.Fatalf("Fail: ok=%v err=%v", ok, err)
	}
	got, _ := r.GetByID(ctx, in.ID)
	if got.Status != model.StatusQueued || got.Attempts != 1 {
		t.Fatalf("want Queued attempts=1, got %s attempts=%d", got.Status, got.Attempts)
	}
	if got.RunAt.Before(time.Now()) {
		t.Fatal("run_at должен быть в будущем (backoff)")
	}
}

func TestFailExhausted(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 2}
	r.Create(ctx, in)

	// попытка 1: retry
	r.Claim(ctx, "w1", 30*time.Second)
	r.Fail(ctx, in.ID, "w1", errors.New("e1"), time.Millisecond)
	// сдвигаем run_at в прошлое, чтобы снова захватить
	r.Pool().Exec(ctx, `UPDATE tasks SET run_at=now()-interval '1s' WHERE id=$1`, in.ID)
	// попытка 2: исчерпали (attempts 1+1=2, 2<2=false)
	r.Claim(ctx, "w2", 30*time.Second)
	ok, err := r.Fail(ctx, in.ID, "w2", errors.New("e2"), time.Millisecond)
	if err != nil || !ok {
		t.Fatalf("Fail: ok=%v err=%v", ok, err)
	}
	got, _ := r.GetByID(ctx, in.ID)
	if got.Status != model.StatusFailed || got.Attempts != 2 {
		t.Fatalf("want Failed attempts=2, got %s attempts=%d", got.Status, got.Attempts)
	}
	if got.Error == nil || *got.Error != "e2" {
		t.Fatalf("error not stored: %v", got.Error)
	}
}

func TestRequeueStale(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	r.Create(ctx, in)
	r.Claim(ctx, "w1", 30*time.Second)

	// имитируем истёкший lease
	if _, err := r.Pool().Exec(ctx,
		`UPDATE tasks SET locked_until=now()-interval '1s' WHERE id=$1`, in.ID); err != nil {
		t.Fatal(err)
	}

	n, err := r.RequeueStale(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("want 1 requeued, got %d", n)
	}
	got, _ := r.GetByID(ctx, in.ID)
	if got.Status != model.StatusQueued || got.LockedBy != nil || got.LockedUntil != nil {
		t.Fatalf("bad after requeue: status=%s locked_by=%v locked_until=%v", got.Status, got.LockedBy, got.LockedUntil)
	}
	if got.Attempts != 0 {
		t.Fatalf("attempts must NOT increment, got %d", got.Attempts)
	}
}

func TestRequeueStaleIgnoresLiveLease(t *testing.T) {
	r := newTestRepo(t)
	ctx := context.Background()
	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	r.Create(ctx, in)
	r.Claim(ctx, "w1", 30*time.Second) // lease ещё жив

	n, err := r.RequeueStale(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("want 0 requeued (lease alive), got %d", n)
	}
}
