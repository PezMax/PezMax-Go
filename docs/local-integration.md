# 本地起真库跑集成测试

集成测试在真实 PostgreSQL / Redis 上跑：

- `POST /api/auth/login` 拿 `accessToken`；
- `GET /api/user/info`：带 token 返回正确身份，不带/错误 token 返回 401；
- `GET /datum/file/tree`：返回的树里必须出现预置的已过审文件 `ci-tree-probe.pdf`。

CI 的 `integration (postgres+redis+minio)` job 使用同一套环境（名称沿用历史值，实际只启动 postgres/redis）。

## 一键（推荐）

```bash
bash scripts/it.sh
```

脚本不依赖未提交的 `.env`，自己完成：

1. 启动隔离的 PostgreSQL（`127.0.0.1:25433`）和 Redis（`127.0.0.1:26380`）；
2. 建库 `pezmax_it`，导入 `k_admin/tests/data/admin_pg.sql` 与 `k_admin/sql/ptmj_schema.sql`；
3. 种一条已过审文件 `ci-tree-probe.pdf`；
4. 生成临时系统配置（`security.captcha_enabled=false`），通过 `KADMIN_SYSTEM_CONFIG_PATH` 注入；
5. 编译并启动后端（`127.0.0.1:19033`），等 `/api/auth/captcha` 就绪；
6. 跑 `go test -tags=integration ./internal/integration/... -count=1 -v`；
7. 结束后删除容器与临时文件。

需要：Docker、Go 1.22.10+、curl。Windows 上用 Git Bash 或 WSL 执行。

> 端口 25433/26380/19033 是脚本专用的，避开仓库根 Compose 的 25432/26379/9033，可以同时开着开发环境。

## 本次实际运行记录

环境：Windows + Docker Desktop，本机已有 `postgres:16-alpine`、`redis:7-alpine` 镜像，Git Bash。

```text
$ bash scripts/it.sh
==> starting PostgreSQL and Redis containers
==> waiting for PostgreSQL and Redis
==> loading schema and seeding one approved file
==> building backend
==> starting backend on 127.0.0.1:19033
==> running integration tests
=== RUN   TestLoginThenAuthenticatedInfoAndTree
    login_tree_test.go:103: auth ok (no-token=401, bad-token=401, valid=admin); tree contains "ci-tree-probe.pdf"
--- PASS: TestLoginThenAuthenticatedInfoAndTree (0.19s)
PASS
ok  	github.com/GoAdminGroup/go-admin/internal/integration	1.375s
```

截图/日志位置：运行 `bash scripts/it.sh` 时终端输出即可；脚本失败时会额外打印后端日志。

有效性验证（本地）：把 `identity.Username` 的断言临时改成 `"wrong-admin"` 后，测试失败并输出
`user info username="admin", want "wrong-admin"`；恢复断言后重新运行 `PASS`（1.359s）。
CI 上的红/绿两次运行记录见 PR 描述。

## 手动跑（不用脚本时）

1. 起依赖并准备数据：

```bash
docker run -d --name pezmax-it-postgres \
  -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=it -e POSTGRES_DB=pezmax_it \
  -p 127.0.0.1:25433:5432 postgres:16-alpine
docker run -d --name pezmax-it-redis \
  -p 127.0.0.1:26380:6379 redis:7-alpine redis-server --requirepass it

docker exec -i pezmax-it-postgres psql -U postgres -d pezmax_it -v ON_ERROR_STOP=1 < k_admin/tests/data/admin_pg.sql
docker exec -i pezmax-it-postgres psql -U postgres -d pezmax_it -v ON_ERROR_STOP=1 < k_admin/sql/ptmj_schema.sql
docker exec -i pezmax-it-postgres psql -U postgres -d pezmax_it -v ON_ERROR_STOP=1 <<'SQL'
DELETE FROM ptmj_file WHERE file_name = 'ci-tree-probe.pdf';
INSERT INTO ptmj_file (user_id, file_name, file_url, file_size, file_format, file_year, file_type, file_school, file_subject, reviewer, file_status, del_flag, create_by, update_by)
VALUES (1, 'ci-tree-probe.pdf', 'http://127.0.0.1/ci-tree-probe.pdf', 12, 'pdf', 2026, 1, 'CI School', 'CI Subject', 'ci', 1, 0, 'ci', 'ci');
SQL
```

2. 生成关闭验证码的临时配置：

```bash
echo '{"security.captcha_enabled":"false"}' > /tmp/ci-system-config.json
```

3. 启动后端（环境变量也可写进本地 `k_admin/.env`，但 CI 不依赖它）：

```bash
cd k_admin
KADMIN_DB_HOST=127.0.0.1 KADMIN_DB_PORT=25433 KADMIN_DB_USER=postgres \
KADMIN_DB_PASSWORD=it KADMIN_DB_NAME=pezmax_it \
KADMIN_APP_HOST=127.0.0.1 KADMIN_APP_PORT=19033 KADMIN_APP_DEBUG=true \
KADMIN_REDIS_HOST=127.0.0.1 KADMIN_REDIS_PORT=26380 KADMIN_REDIS_PASSWORD=it KADMIN_REDIS_DB=0 \
KADMIN_JWT_SECRET=it-only-jwt-secret-at-least-32-bytes KADMIN_MINIO_ENABLED=false \
KADMIN_SYSTEM_CONFIG_PATH=/tmp/ci-system-config.json \
  go run .
```

4. 另开终端跑测试：

```bash
cd k_admin
PEZMAX_IT_BASE_URL=http://127.0.0.1:19033 \
PEZMAX_IT_USER=admin \
PEZMAX_IT_PASS=admin \
PEZMAX_IT_FILE_NAME=ci-tree-probe.pdf \
  go test -tags=integration ./internal/integration/... -count=1 -v
```

Windows PowerShell 用 `$env:XXX='...'` 逐条设置。

## 验证码

仓库 `k_admin/data/system_config.json` 默认 `security.captcha_enabled=true`，
`POST /api/auth/login` 不带验证码会返回 400。集成测试不改仓库里的默认配置，
而是由脚本/CI 写一份临时 JSON 并通过 `KADMIN_SYSTEM_CONFIG_PATH` 指向它。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `PEZMAX_IT_BASE_URL` | 必填 | 后端地址 |
| `PEZMAX_IT_USER` | `admin` | 登录账号 |
| `PEZMAX_IT_PASS` | `admin` | 登录密码 |
| `PEZMAX_IT_FILE_NAME` | `ci-tree-probe.pdf` | 断言出现在树里的文件 |

## CI 对应 job

`.github/workflows/ci.yml` 的 `integration (postgres+redis+minio)` job：

| 步骤 | 内容 |
|---|---|
| services | `postgres:16-alpine`、`bitnamilegacy/redis:7.2`（带密码健康检查） |
| 数据库 | `psql` 导入 `admin_pg.sql`、`ptmj_schema.sql`，并种 `ci-tree-probe.pdf` |
| 配置 | 写临时 `k_admin/.env` 和 `/tmp/ci-system-config.json`（验证码关闭） |
| 启动 | 编译后端，等待 `GET /api/auth/captcha` 返回 200 |
| 测试 | `go test -tags=integration ./internal/integration/... -count=1 -v` |
| 清理 | `trap` 关闭后端；job 限时 15 分钟，失败时打印后端日志 |

MinIO 不在这个 job 里：测试设置 `KADMIN_MINIO_ENABLED=false`，登录/信息/文件树链路不读写对象存储，保留空服务只会拖慢或拖挂。job 名称沿用 `integration (postgres+redis+minio)`，避免改变既有检查上下文。

## 常见问题

| 现象 | 原因 | 处理 |
|---|---|---|
| 端口被占用 | 上次脚本没清理 | `docker rm -f pezmax-it-postgres pezmax-it-redis` |
| backend did not become ready | 配置/数据库错误 | 看脚本打印的后端日志 |
| 登录 400 | 验证码仍开启 | 确认 `KADMIN_SYSTEM_CONFIG_PATH` 指向的文件里是 `false` |
| token 校验失败 | 登录未成功或 JWT 密钥不一致 | 核对 `KADMIN_JWT_SECRET` |
| 树里没有文件 | 种子没导进去或未过审 | 确认 `file_status=1 AND del_flag=0` |
