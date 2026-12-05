# 反向代理下获取真实客户端 IP

登录审计、业务审计、请求日志都通过 `c.ClientIP()` 记录来源 IP。请求经过反向代理后，
`RemoteAddr` 是代理地址（常见为 `127.0.0.1` 或容器网段地址），真实客户端在
`X-Forwarded-For` / `X-Real-IP` 里。本文说明后端如何可信地取到它。

## 结论

- 后端启动时读取 `KADMIN_TRUSTED_PROXIES`（逗号分隔的 CIDR 白名单）；
- 只有**直连对端**在白名单内，才读取转发头；
- `X-Forwarded-For` 从**右往左**找第一个不在白名单里的地址；
- 头里出现非法值就整条丢弃，回退 `RemoteAddr`；
- 白名单为空 = 谁都不信，转发头一律忽略。

## 为什么不能直接取 X-Forwarded-For 第一个

`X-Forwarded-For` 是客户端和每一跳代理都能追加的。假设 nginx 用
`$proxy_add_x_forwarded_for` 追加，客户端可以自带：

```
X-Forwarded-For: 1.2.3.4      ← 客户端伪造
```

到后端就变成 `1.2.3.4, 真实IP`。如果直接取第一个，攻击者可以把登录审计里的 IP
伪造成任意值，审计失去意义。

从右往左取，最右边是离后端最近、由可信代理写入的地址；左侧伪造值不会被采用。

## 配置

`k_admin/.env`：

```dotenv
# 只填反向代理的地址/网段
KADMIN_TRUSTED_PROXIES=127.0.0.1/32
```

取值示例：

| 场景 | 值 |
|---|---|
| 本机 nginx（和后端同机） | `127.0.0.1/32` |
| Docker Compose 内置 edge | 边缘代理所在网段，如 `172.16.0.0/12` |
| 独立网关 | 网关的回源地址，如 `10.20.0.0/24` |
| 直连部署（无代理） | 留空 |

**不要填 `0.0.0.0/0`**，等于信任任何来源的转发头。

使用仓库级 `docker-compose.yml` 时，变量会透传给 `kadmin` 容器；不设置则忽略转发头。

## 代理侧必须写入的头

`deploy/kadmin-proxy-headers.conf` 已经包含：

```nginx
proxy_set_header Host $host;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
```

要求：

- `X-Real-IP` 必须是 `$remote_addr`，不能用客户端传来的值；
- `X-Forwarded-For` 用 `$proxy_add_x_forwarded_for` 追加，或单跳时直接覆盖为 `$remote_addr`；
- 如果 nginx 前面还有 CDN/LB，把它的回源段加进 `set_real_ip_from`，并同步加入
  `KADMIN_TRUSTED_PROXIES`。

## 验证

### 1. 单元测试

```bash
cd k_admin
go test ./internal/kadmin/clientip/... -count=1 -v
```

覆盖：直连、直连伪造、可信代理、全链可信、非法头、IPv6、X-Real-IP 回退。

### 2. 直连后端并伪造头

```bash
curl -s -X POST http://127.0.0.1:9033/api/auth/login \
  -H 'Content-Type: application/json' \
  -H 'X-Forwarded-For: 8.8.8.8' \
  -d '{"username":"admin","password":"wrong"}'
```

查库：

```sql
SELECT id, account, ip, result, occurred_at
FROM kadmin_login_audits ORDER BY id DESC LIMIT 3;
```

期望 `ip = 127.0.0.1`，不是 `8.8.8.8`。

### 3. 经过代理

```bash
curl -s -X POST http://127.0.0.1:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"wrong"}'
```

期望记录的是真实客户端地址（本机测试即 `127.0.0.1`；用手机/另一台机器访问时应为其内网 IP）。

### 4. 看启动日志

```
可信代理已启用：127.0.0.1/32
```

或：

```
未配置 KADMIN_TRUSTED_PROXIES，所有转发头将被忽略，客户端 IP 取直连地址
```

## 排查

| 现象 | 原因 | 处理 |
|---|---|---|
| 记录仍是代理 IP | 白名单没包含代理地址 | 按实际来源改 `KADMIN_TRUSTED_PROXIES` |
| 记录成伪造值 | 白名单过宽（如 `0.0.0.0/0`） | 收窄到代理网段 |
| 记录为空 | `RemoteAddr` 异常 | 检查是否被其他中间件改写 |
| 本机全 `127.0.0.1` | 本来就是本机访问 | 用另一台设备验证 |

## 实现位置

- `k_admin/internal/kadmin/clientip/clientip.go`：解析与中间件
- `k_admin/main.go`：关闭 Gin 自带的转发头读取，安装中间件
- `k_admin/internal/kadmin/modules/loginlogs/`：写入登录审计
