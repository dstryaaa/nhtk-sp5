package worker

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
)

func newTestRepo(t *testing.T) *repo.Repo {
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
	if _, err := r.Pool().Exec(ctx, "TRUNCATE tasks RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return r
}

func TestWorkerProcessesTask(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1,2,3]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}

	p := New(r, 1, 30*time.Second, 50*time.Millisecond, 10*time.Millisecond)
	go p.Start(ctx)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := r.GetByID(ctx, in.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == model.StatusSucceeded {
			var res map[string]float64
			json.Unmarshal(got.Result, &res)
			if res["sum"] != 6 {
				t.Fatalf("want sum=6, got %v", res)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, _ := r.GetByID(ctx, in.ID)
	t.Fatalf("task not succeeded in 3s, status=%s", got.Status)
}

func TestWorkerGracefulShutdown(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithCancel(context.Background())

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1,2]}`), MaxAttempts: 3}
	if err := r.Create(ctx, in); err != nil {
		t.Fatal(err)
	}

	p := New(r, 1, 30*time.Second, 20*time.Millisecond, 10*time.Millisecond)
	done := make(chan struct{})
	go func() { p.Start(ctx); close(done) }()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not exit on cancel")
	}
}

func TestBackoff(t *testing.T) {
	p := New(nil, 1, 30*time.Second, time.Second, 100*time.Millisecond)
	cases := []struct {
		attempts int
		want     time.Duration
	}{
		{0, 100 * time.Millisecond},
		{1, 200 * time.Millisecond},
		{2, 400 * time.Millisecond},
		{10, time.Minute}, // cap
	}
	for _, c := range cases {
		if got := p.backoff(c.attempts); got != c.want {
			t.Fatalf("backoff(%d)=%v, want %v", c.attempts, got, c.want)
		}
	}
}

func TestRunReaper(t *testing.T) {
	r := newTestRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	in := &model.Task{Type: "sum", Payload: json.RawMessage(`{"numbers":[1]}`), MaxAttempts: 3}
	r.Create(context.Background(), in)
	r.Claim(context.Background(), "w1", 30*time.Second)
	// истёкший lease
	r.Pool().Exec(context.Background(), `UPDATE tasks SET locked_until=now()-interval '1s' WHERE id=$1`, in.ID)

	RunReaper(ctx, r, 50*time.Millisecond) // вернётся по ctx

	got, _ := r.GetByID(context.Background(), in.ID)
	if got.Status != model.StatusQueued {
		t.Fatalf("reaper did not requeue: %s", got.Status)
	}
}

func TestItoa(t *testing.T) {
	cases := map[int]string{0: "0", 1: "1", 9: "9", 10: "10", 123: "123"}
	for n, want := range cases {
		if got := itoa(n); got != want {
			t.Fatalf("itoa(%d)=%q, want %q", n, got, want)
		}
	}
}
