package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/dstryaaa/nhtk-sp5/internal/repo"
)

type Pool struct {
	repo  *repo.Repo
	n     int
	lease time.Duration
	poll  time.Duration
	base  time.Duration // база backoff
}

func New(r *repo.Repo, workers int, lease, poll, backoffBase time.Duration) *Pool {
	return &Pool{repo: r, n: workers, lease: lease, poll: poll, base: backoffBase}
}

// Start запускает n горутин и блокируется, пока ctx не отменён.
// Graceful: по отмене ctx worker завершает текущую задачу, потом выходит.
func (p *Pool) Start(ctx context.Context) {
	done := make(chan struct{}, p.n)
	for i := 0; i < p.n; i++ {
		go func(id int) {
			defer func() { done <- struct{}{} }()
			p.runWorker(ctx, workerID(id))
		}(i)
	}
	for i := 0; i < p.n; i++ {
		<-done // ждём всех — graceful shutdown
	}
}

func workerID(i int) string {
	return "worker-" + itoa(i)
}

func itoa(i int) string {
	// без strconv, чтобы не плодить импорты — на самом деле лучше strconv
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

func (p *Pool) runWorker(ctx context.Context, id string) {
	for {
		// 1. Проверяем отмену ПЕРЕД захватом — не берём новые задачи после shutdown.
		select {
		case <-ctx.Done():
			return
		default:
		}

		// 2. Захват.
		t, err := p.repo.Claim(ctx, id, p.lease)
		if err != nil {
			if errors.Is(err, repo.ErrNoTask) {
				// пусто — спим, но реагируем на отмену
				select {
				case <-ctx.Done():
					return
				case <-time.After(p.poll):
				}
				continue
			}
			log.Printf("[%s] claim: %v", id, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(p.poll):
			}
			continue
		}

		// 3. Выполнение. context.WithoutCancel: graceful shutdown НЕ рвёт
		// текущую задачу на середине — даём ей завершиться.
		execCtx := context.WithoutCancel(ctx)
		result, execErr := p.execute(execCtx, t)

		// 4. Фиксация результата. Для фиксации тоже не отменяем по ctx —
		// иначе потеряем результат при shutdown.
		fixCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		if execErr == nil {
			ok, err := p.repo.Complete(fixCtx, t.ID, id, result)
			if err != nil {
				log.Printf("[%s] complete %s: %v", id, t.ID, err)
			}
			if !ok {
				log.Printf("[%s] complete %s: задача потеряна (lease?)", id, t.ID)
			}
		} else {
			backoff := p.backoff(t.Attempts)
			ok, err := p.repo.Fail(fixCtx, t.ID, id, execErr, backoff)
			if err != nil {
				log.Printf("[%s] fail %s: %v", id, t.ID, err)
			}
			if !ok {
				log.Printf("[%s] fail %s: задача потеряна (lease?)", id, t.ID)
			}
			log.Printf("[%s] task %s failed (attempt %d/%d): %v", id, t.ID, t.Attempts+1, t.MaxAttempts, execErr)
		}
		cancel()
	}
}

func (p *Pool) execute(ctx context.Context, t *model.Task) (json.RawMessage, error) {
	h, ok := Handlers[t.Type]
	if !ok {
		return nil, fmt.Errorf("unknown type %q", t.Type)
	}
	return h(t.Payload)
}

// backoff: base * 2^attempts, cap 1 минута.
func (p *Pool) backoff(attempts int) time.Duration {
	d := p.base
	for i := 0; i < attempts; i++ {
		d *= 2
		if d > time.Minute {
			return time.Minute
		}
	}
	return d
}
