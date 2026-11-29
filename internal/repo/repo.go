package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNoTask = errors.New("no task to claim")
var ErrNotFound = errors.New("task not found")
var ErrNotCancellable = errors.New("task is not cancellable")

type Repo struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, dsn string) (*Repo, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	cfg.MaxConns = 10
	cfg.MaxConnLifetime = time.Hour

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return &Repo{pool: pool}, nil
}

func (r *Repo) Pool() *pgxpool.Pool            { return r.pool }
func (r *Repo) Close()                         { r.pool.Close() }
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

const taskColumns = `id, type, payload, status, attempts, max_attempts,
	result, error, run_at, locked_by, locked_until, created_at, updated_at`

func (r *Repo) Create(ctx context.Context, t *model.Task) error {
	maxAtt := t.MaxAttempts
	if maxAtt <= 0 {
		maxAtt = 3 // дефолт на уровне репо, если сервис не задал
	}
	row := r.pool.QueryRow(ctx,
		`INSERT INTO tasks (type, payload, max_attempts)
		 VALUES ($1, $2, $3)
		 RETURNING `+taskColumns,
		t.Type, t.Payload, maxAtt)
	return scanTask(row, t)
}

func (r *Repo) GetByID(ctx context.Context, id string) (*model.Task, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+taskColumns+` FROM tasks WHERE id = $1`, id)
	t := &model.Task{}
	if err := scanTask(row, t); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return t, nil
}

// List — фильтр по статусу (опционально) + пагинация.
// total приходит из count(*) OVER() — одно чтение, без гонки между count и select.
// SQL собирается динамически: при пустом статусе WHERE нет — индекс используется корректно.
// Параметры только через $N — SQL-инъекции нет, статус уже провалидирован в handler.
func (r *Repo) List(ctx context.Context, status model.Status, limit, offset int) ([]*model.Task, int, error) {
	q := `SELECT ` + taskColumns + `, count(*) OVER() AS total FROM tasks`
	args := []any{}

	if status != "" {
		q += ` WHERE status = $1`
		args = append(args, string(status))
	}

	// Номера параметров для LIMIT/OFFSET зависят от того, был ли WHERE.
	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	q += ` ORDER BY created_at DESC, id LIMIT $` + strconv.Itoa(limitPos) +
		` OFFSET $` + strconv.Itoa(offsetPos)
	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []*model.Task
	total := 0
	for rows.Next() {
		t := &model.Task{}
		if err := scanTaskWithTotal(rows, t, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// Cancel попытается перевести Queued -> Cancelled.
// Возвращает актуальную задачу после попытки.
// Атомарность: условие статуса внутри UPDATE, гонка с claim исключена блокировкой строки.
func (r *Repo) Cancel(ctx context.Context, id string) (*model.Task, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE tasks SET status='Cancelled', locked_by=NULL, locked_until=NULL
		 WHERE id=$1 AND status='Queued'`, id)
	if err != nil {
		return nil, fmt.Errorf("cancel update: %w", err)
	}

	t, err := r.GetByID(ctx, id)
	if err != nil {
		return nil, err // ErrNotFound
	}

	if tag.RowsAffected() == 1 {
		return t, nil // только что отменили
	}
	// rows=0: либо уже Cancelled (идемпотентно), либо Running/Succeeded/Failed
	if t.Status == model.StatusCancelled {
		return t, nil
	}
	return t, ErrNotCancellable // service пробросит как 409
}

// Claim атомарно захватывает одну задачу.
// FOR UPDATE SKIP LOCKED: не ждём залоченные, берём следующую.
// WHERE status='Queued' в подзапросе: не берём Running/Cancelled.
func (r *Repo) Claim(ctx context.Context, workerID string, lease time.Duration) (*model.Task, error) {
	row := r.pool.QueryRow(ctx,
		`UPDATE tasks
		 SET status='Running', locked_by=$1, locked_until=now()+$2::interval,
		     attempts=attempts, updated_at=now()
		 WHERE id = (
		     SELECT id FROM tasks
		     WHERE status='Queued' AND run_at <= now()
		     ORDER BY run_at
		     LIMIT 1
		     FOR UPDATE SKIP LOCKED
		 )
		 RETURNING `+taskColumns,
		workerID, lease.String())
	t := &model.Task{}
	if err := scanTask(row, t); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoTask
		}
		return nil, fmt.Errorf("claim: %w", err)
	}
	return t, nil
}

// Complete фиксирует успех. 0 строк → worker потерял задачу, результат не пишем.
func (r *Repo) Complete(ctx context.Context, id, workerID string, result json.RawMessage) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE tasks
		 SET status='Succeeded', result=$1, error=NULL,
		     locked_by=NULL, locked_until=NULL, updated_at=now()
		 WHERE id=$2 AND locked_by=$3 AND status='Running'`,
		result, id, workerID)
	if err != nil {
		return false, fmt.Errorf("complete: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Fail: retry (attempts+1 < max) или Failed (исчерпали). 0 строк → потеряли задачу.
func (r *Repo) Fail(ctx context.Context, id, workerID string, cause error, backoff time.Duration) (bool, error) {
	// Один UPDATE с CASE: атомарно решает retry vs Failed по attempts+1 < max_attempts.
	tag, err := r.pool.Exec(ctx,
		`UPDATE tasks
		 SET attempts = attempts + 1,
		     status   = CASE WHEN attempts + 1 < max_attempts THEN 'Queued' ELSE 'Failed' END,
		     error    = CASE WHEN attempts + 1 < max_attempts THEN NULL ELSE $1 END,
		     run_at   = CASE WHEN attempts + 1 < max_attempts THEN now() + $2::interval ELSE run_at END,
		     locked_by    = NULL,
		     locked_until = NULL,
		     updated_at   = now()
		 WHERE id=$3 AND locked_by=$4 AND status='Running'`,
		cause.Error(), backoff.String(), id, workerID)
	if err != nil {
		return false, fmt.Errorf("fail: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RequeueStale возвращает в очередь задачи с истёкшим lease.
// attempts НЕ инкрементим: worker умер, задача не «провалилась».
// Возвращает число восстановленных задач (для логов/тестов).
func (r *Repo) RequeueStale(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE tasks
		 SET status='Queued', locked_by=NULL, locked_until=NULL, updated_at=now()
		 WHERE status='Running' AND locked_until < now()`)
	if err != nil {
		return 0, fmt.Errorf("requeue stale: %w", err)
	}
	return tag.RowsAffected(), nil
}

func scanTask(row pgx.Row, t *model.Task) error {
	return row.Scan(
		&t.ID, &t.Type, &t.Payload, &t.Status, &t.Attempts, &t.MaxAttempts,
		&t.Result, &t.Error, &t.RunAt, &t.LockedBy, &t.LockedUntil,
		&t.CreatedAt, &t.UpdatedAt,
	)
}

// scanTaskWithTotal — как scanTask, но читает ещё и total из окна count(*).
func scanTaskWithTotal(row pgx.Row, t *model.Task, total *int) error {
	return row.Scan(
		&t.ID, &t.Type, &t.Payload, &t.Status, &t.Attempts, &t.MaxAttempts,
		&t.Result, &t.Error, &t.RunAt, &t.LockedBy, &t.LockedUntil,
		&t.CreatedAt, &t.UpdatedAt, total,
	)
}

// Truncate очищает таблицу между интеграционными тестами.
func (r *Repo) Truncate(ctx context.Context) error {
	if _, err := r.pool.Exec(ctx, "TRUNCATE tasks RESTART IDENTITY CASCADE"); err != nil {
		return fmt.Errorf("truncate: %w", err) // ТОЛЬКО при ошибке!
	}
	return nil
}
