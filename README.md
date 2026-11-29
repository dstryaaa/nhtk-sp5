# Очередь фоновых задач (Go + PostgreSQL)

REST API для постановки фоновых задач. PostgreSQL как хранилище очереди, несколько worker'ов с атомарным захватом через `FOR UPDATE SKIP LOCKED`.

## Бизнес-требования

- Принимать задачи через API, не держать HTTP-запрос.
- Клиент получает ID и позже проверяет статус.
- После перезапуска сервис продолжает обработку.
- Минимум 2 безопасных типа задач (без исполнения произвольного кода).

## Функционал

- Статусы: `Queued`, `Running`, `Succeeded`, `Failed`, `Cancelled`.
- Атомарный захват: один job — один worker.
- Retry с экспоненциальным backoff, лимит `max_attempts` (1..10).
- Lease: упавший worker — задача возвращается в очередь по `locked_until < now()`.
- Graceful shutdown: workers завершают текущие задачи.
- Отмена только `Queued`; `Running` — 409.
- Идемпотентность: `Complete`/`Fail` с `WHERE locked_by=$worker AND status='Running'`.
- `/health` проверяет БД.

## Типы задач

| Тип | payload | result |
|---|---|---|
| `sum` | `{"numbers":[1,2,3]}` | `{"sum":6}` |
| `text_analysis` | `{"text":"hello world"}` | `{"chars":11,"words":2,"unique_words":2}` |

Валидация payload в `service`, whitelist в `worker.Handlers`. Никакого eval/exec.

## Эндпоинты

### POST /api/tasks

Тело:
```json
{"type":"sum","payload":{"numbers":[1,2,3]},"max_attempts":3}
```

- `201` — задача создана.
- `400` — `invalid_task` / `invalid_json`.

### GET /api/tasks/{id}

- `200` — задача.
- `404` — `task_not_found`.
- `400` — `invalid_id`.

### GET /api/tasks?status=running&limit=20&offset=0

- `200` — `{"items":[...],"total":N,"limit":20,"offset":0}`.
- `400` — `invalid_paging` / `invalid_status`.

### POST /api/tasks/{id}/cancel

- `200` — отменена (или уже была отменена — идемпотентно).
- `404` — нет задачи.
- `409` — `not_cancellable` (Running/Succeeded/Failed).

### GET /health

- `200` — `{"status":"ok","db":"up"}`.
- `503` — `{"status":"unhealthy","db":"down","error":"..."}`.

### Формат ошибок

```json
{"error":{"code":"task_not_found","message":"задача не найдена"}}
```

## Развёртывание (WSL + PostgreSQL)

```bash
sudo service postgresql start
createdb tasks
createdb tasks_test

# схема (идемпотентно)
psql "postgres:///tasks?host=/var/run/postgresql" -f migrations/0001_init.up.sql
psql "postgres:///tasks_test?host=/var/run/postgresql" -f migrations/0001_init.up.sql

cp .env.example .env
```

Переменные в `.env`:

```
DATABASE_URL=postgres:///tasks?host=/var/run/postgresql
HTTP_PORT=8080
WORKERS_COUNT=2
LEASE_DURATION=60s
POLL_INTERVAL=1s
```

Запуск:

```bash
go run ./cmd/api
```

## Тестирование

```bash
./run_tests.sh
```

Скрипт: миграции → `go test -race -p 1` → `coverage.out` → `coverage.html`.

- Покрытие: **81.7%** (`go tool cover -func=coverage.out`).
- HTML-отчёт: `coverage.html`.
- `cmd/` исключён из подсчёта: `main()` — склейка, не тестируем.

Тесты: успех, retry, исчерпание попыток, отмена Queued, запрет отмены Running, двойной захват, reaper, graceful shutdown, неверные параметры, health.

## Семантика retry / lease / идемпотентности

- **At-least-once**: задача может выполниться дважды при падении worker'а после эффекта.
- **Lease** (60s): должен быть больше максимального времени задачи. Reaper возвращает `Running` с истёкшим lease в `Queued` без инкремента `attempts`.
- **Идемпотентность**: `Complete`/`Fail` идут с `WHERE locked_by=myID AND status='Running'`. 0 строк → задачу потеряли (reaper/чужой worker), результат не пишем.
- **Backoff**: `base * 2^attempts`, cap 1 минута.

## Обоснование SKIP LOCKED

`FOR UPDATE` блокирует строку — один worker. `SKIP LOCKED` пропускает залоченные — параллелизм N workers. Без `SKIP LOCKED` workers ждут на локах — падает пропускная способность. Без `FOR UPDATE` — двойной захват (MVCC-снапшот видит Queued обоим).

## Graceful shutdown

- `signal.NotifyContext(SIGINT, SIGTERM)`.
- HTTP: `srv.Shutdown` — новые запросы не идут, текущие доигрывают.
- Workers: проверяют ctx перед claim; текущую задачу завершают через `context.WithoutCancel`, фиксируют результат. `sync.WaitGroup` ждёт всех.
- Незавершённые по таймауту задачи вернёт reaper по lease.

## Команды

```bash
go build ./cmd/api
go run ./cmd/api
./run_tests.sh
```

## Структура

```
cmd/api/              — main: config, repo, service, http, workers, reaper, signals
internal/config/      — env + .env
internal/httpapi/     — chi router, handlers, ошибки, health
internal/service/     — валидация, whitelist типов
internal/repo/        — SQL: Create/Get/List/Cancel/Claim/Complete/Fail/RequeueStale
internal/worker/      — pool, handlers (sum/text_analysis), reaper
internal/model/       — Task, Status
migrations/           — 0001_init.up.sql / .down.sql
```

## Известные ограничения

- Reaper не инкрементит `attempts`: задача-убийца worker'а может крутиться вечно. В проде — добавить max lease-recoveries.
- Пагинация `count(*) OVER()` не отдаёт `total` при `offset > count` (`items=[]`).