#!/usr/bin/env bash
set -euo pipefail

export CGO_ENABLED=1

if ! pg_isready -q; then
  echo "Postgres не запущен: sudo service postgresql start" >&2
  exit 1
fi

createdb tasks_test 2>/dev/null || true
export DATABASE_URL_TEST="${DATABASE_URL_TEST:-postgres:///tasks_test?host=/var/run/postgresql}"

psql "$DATABASE_URL_TEST" -f migrations/0001_init.up.sql >/dev/null

# cmd/ исключаем: main() — склейка, не тестируем
PKGS=$(go list ./... | grep -v /cmd/)
go test -race -p 1 -coverprofile=coverage.out -covermode=atomic $PKGS

go tool cover -func=coverage.out | tail -1
go tool cover -html=coverage.out -o coverage.html
echo "HTML: $(pwd)/coverage.html"