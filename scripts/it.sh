#!/usr/bin/env bash
# 本地一条命令跑真库集成测试。
# 不依赖仓库里未提交的 .env：脚本自己起 PostgreSQL/Redis、生成临时环境与系统配置。
#
# 用法（仓库根目录，Git Bash / WSL）：
#   bash scripts/it.sh
#
# 需要：docker、go、curl。
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT=$(pwd)

PG_CONTAINER=pezmax-it-postgres
REDIS_CONTAINER=pezmax-it-redis
PG_PORT=25433
REDIS_PORT=26380
APP_PORT=19033
DB_NAME=pezmax_it
DB_PASSWORD=it
REDIS_PASSWORD=it
JWT_SECRET=it-only-jwt-secret-at-least-32-bytes
SEED_FILE=ci-tree-probe.pdf

WORK_DIR=$(mktemp -d)
APP_PID=""

cleanup() {
  if [ -n "$APP_PID" ]; then
    kill "$APP_PID" 2>/dev/null || true
    wait "$APP_PID" 2>/dev/null || true
  fi
  docker rm -f "$PG_CONTAINER" "$REDIS_CONTAINER" >/dev/null 2>&1 || true
  rm -rf "$WORK_DIR"
}
trap cleanup EXIT

echo "==> starting PostgreSQL and Redis containers"
docker rm -f "$PG_CONTAINER" "$REDIS_CONTAINER" >/dev/null 2>&1 || true
docker run -d --name "$PG_CONTAINER" \
  -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD="$DB_PASSWORD" -e POSTGRES_DB="$DB_NAME" \
  -p "127.0.0.1:${PG_PORT}:5432" postgres:16-alpine >/dev/null
docker run -d --name "$REDIS_CONTAINER" \
  -p "127.0.0.1:${REDIS_PORT}:6379" redis:7-alpine \
  redis-server --requirepass "$REDIS_PASSWORD" >/dev/null

echo "==> waiting for PostgreSQL and Redis"
for _ in $(seq 1 60); do
  if docker exec "$PG_CONTAINER" pg_isready -U postgres -d "$DB_NAME" >/dev/null 2>&1; then break; fi
  sleep 1
done
docker exec "$PG_CONTAINER" pg_isready -U postgres -d "$DB_NAME" >/dev/null
for _ in $(seq 1 60); do
  if docker exec "$REDIS_CONTAINER" redis-cli -a "$REDIS_PASSWORD" ping 2>/dev/null | grep -q PONG; then break; fi
  sleep 1
done

echo "==> loading schema and seeding one approved file"
docker exec -i "$PG_CONTAINER" psql -U postgres -d "$DB_NAME" -v ON_ERROR_STOP=1 \
  < k_admin/tests/data/admin_pg.sql >/dev/null
docker exec -i "$PG_CONTAINER" psql -U postgres -d "$DB_NAME" -v ON_ERROR_STOP=1 \
  < k_admin/sql/ptmj_schema.sql >/dev/null
docker exec -i "$PG_CONTAINER" psql -U postgres -d "$DB_NAME" -v ON_ERROR_STOP=1 >/dev/null <<SQL
DELETE FROM ptmj_file WHERE file_name = '$SEED_FILE';
INSERT INTO ptmj_file (user_id, file_name, file_url, file_size, file_format, file_year, file_type, file_school, file_subject, reviewer, file_status, del_flag, create_by, update_by)
VALUES (1, '$SEED_FILE', 'http://127.0.0.1/$SEED_FILE', 12, 'pdf', 2026, 1, 'CI School', 'CI Subject', 'ci', 1, 0, 'ci', 'ci');
SQL

SYSTEM_CONFIG="$WORK_DIR/system_config.json"
printf '%s\n' '{"security.captcha_enabled":"false"}' > "$SYSTEM_CONFIG"
# Git Bash 下 Go 是原生 Windows 程序，环境变量不会自动做路径转换。
if command -v cygpath >/dev/null 2>&1; then
  SYSTEM_CONFIG="$(cygpath -w "$SYSTEM_CONFIG")"
fi

echo "==> building backend"
(cd k_admin && go build -o "$WORK_DIR/kadmin" .)

echo "==> starting backend on 127.0.0.1:${APP_PORT}"
KADMIN_DB_HOST=127.0.0.1 \
KADMIN_DB_PORT="$PG_PORT" \
KADMIN_DB_USER=postgres \
KADMIN_DB_PASSWORD="$DB_PASSWORD" \
KADMIN_DB_NAME="$DB_NAME" \
KADMIN_APP_HOST=127.0.0.1 \
KADMIN_APP_PORT="$APP_PORT" \
KADMIN_APP_DEBUG=true \
KADMIN_REDIS_HOST=127.0.0.1 \
KADMIN_REDIS_PORT="$REDIS_PORT" \
KADMIN_REDIS_PASSWORD="$REDIS_PASSWORD" \
KADMIN_REDIS_DB=0 \
KADMIN_JWT_SECRET="$JWT_SECRET" \
KADMIN_MINIO_ENABLED=false \
KADMIN_SYSTEM_CONFIG_PATH="$SYSTEM_CONFIG" \
  "$WORK_DIR/kadmin" > "$WORK_DIR/kadmin.log" 2>&1 &
APP_PID=$!

ready=0
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${APP_PORT}/api/auth/captcha" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done
if [ "$ready" != "1" ]; then
  echo "backend did not become ready; log:" >&2
  cat "$WORK_DIR/kadmin.log" >&2
  exit 1
fi

echo "==> running integration tests"
set +e
(
  cd k_admin
  PEZMAX_IT_BASE_URL="http://127.0.0.1:${APP_PORT}" \
  PEZMAX_IT_USER=admin \
  PEZMAX_IT_PASS=admin \
  PEZMAX_IT_FILE_NAME="$SEED_FILE" \
    go test -tags=integration ./internal/integration/... -count=1 -v
)
status=$?
set -e

if [ "$status" != "0" ]; then
  echo "integration failed; backend log:" >&2
  cat "$WORK_DIR/kadmin.log" >&2
fi
exit "$status"
