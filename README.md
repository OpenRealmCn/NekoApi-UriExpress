# UriExpress

为同一 New API 账户的有效密钥分配一个专属 Base URL。Go 服务负责开通、查询和鉴权；随附的 Nginx 将通过鉴权的 `/v1/*` 请求转发到已有加速地址，支持 SSE、文件上传和 WebSocket。MySQL 只存本系统数据，无需读取 New API 数据库。

## 首次部署

准备一台有 Docker Compose（支持 `include` 多文件合并，已用 v2.40.3 验证）、OpenSSL 和 HTTPS 入口的 Linux 服务器。在项目目录运行：

```sh
sh deploy/init.sh
```

该命令从示例创建 `config.yaml` 和 `.env`，生成独立的数据库密码、网关密钥、HMAC 密钥和初始管理员密码。已有文件不会被覆盖。默认由 Compose 启动 MySQL 和 Redis。**如已有数据库或缓存，请在首次启动前按[连接已有实例](#连接已有实例)修改 `.env`。** 业务设置填在 `config.yaml`：

| 设置 | 示例 | 用途 |
| --- | --- | --- |
| `public_url` | `https://fast.example.com` | 对外域名，不含路径 |
| `newapi_url` | `https://api.example.com` | New API 站点根地址，用于查询密钥、消费和账户归属 |
| `accelerated_url` | `https://line.example.com/v1` | 已有的加速访问地址，末尾保留 `/v1` |
| `minimum_usage` | `100` | 开通所需的账户累计消费，按整数美元配置，0 免门槛 |
| `quota_per_unit` | `500000` | 每美元对应的额度单位，需与站点设置一致 |

查询和转发必须对应同一套 New API 账户。不要将回源地址指向对外域名。若已有加速域名允许用户绕过网关直连，需在该域名入口限制仅允许本服务出口访问。

```sh
docker compose up -d --build --wait
docker compose ps
curl -fsS http://127.0.0.1:8080/healthz
```

首次启动会创建数据表和管理员。访问 `/admin`，使用 `.env` 中的 `INITIAL_ADMIN_USERNAME` 与 `INITIAL_ADMIN_PASSWORD` 登录。初始化后修改这两个变量不会重置管理员。`config.yaml` 必须允许容器 UID 65532 读取；`.env` 应仅对部署账户可读。修改配置后执行 `docker compose up -d --force-recreate --no-deps app gateway`。

## 连接已有实例

在 `.env` 中分别设置 `MYSQL_MODE` 和 `REDIS_MODE`。`local` 由 Compose 部署，`remote` 只连接已有实例。首次启动、自动更新和回滚都使用这两个设置，远端模式不会拉取对应的数据库镜像或创建对应的容器。

| `MYSQL_MODE` | `REDIS_MODE` | Compose 启动的服务 |
| --- | --- | --- |
| `local` | `local` | app、gateway、mysql、redis |
| `remote` | `local` | app、gateway、redis |
| `local` | `remote` | app、gateway、mysql |
| `remote` | `remote` | app、gateway |

例如，两者都使用远端时，替换 `.env` 中的以下设置，保留其余应用密钥和管理员配置。只使用一个远端实例时，仅修改对应的那一组。

```dotenv
MYSQL_MODE=remote
MYSQL_ADDR=db.example.com:3306
MYSQL_DATABASE=uriexpress
MYSQL_USER=uriexpress
MYSQL_PASSWORD='替换为数据库密码'
MYSQL_TLS=true

REDIS_MODE=remote
REDIS_ADDR=cache.example.com:6380
REDIS_USERNAME=
REDIS_PASSWORD='替换为缓存密码'
REDIS_DB=0
REDIS_TLS=true
```

- 地址填容器可访问的 `主机名:端口`，不带协议。`127.0.0.1` 指向应用容器自身。示例使用 TLS，按各实例的连接要求分别设置；启用时校验服务端证书和主机名。
- MySQL 请先创建 UriExpress 专用数据库，授予业务账号读写、建表、修改表结构和管理索引的权限。`MYSQL_ROOT_PASSWORD` 只用于本地容器，远端模式可删除。
- Redis 使用默认用户时，`REDIS_USERNAME` 留空；无需认证时，`REDIS_PASSWORD` 也留空。`REDIS_DB` 默认为 `0`。限流需要执行 Lua 脚本的权限。

启动前可运行 `docker compose config --services` 和 `docker compose config --images` 检查服务及镜像清单。两项都为 `remote` 时只应看到 `app`、`gateway` 和它们共用的应用镜像。

**已有部署切换到远端**：旧 `.env` 未设置模式时仍按本地部署处理。先同步新版 `compose.yaml` 和 `deploy/compose/`。若已开启自动更新，先暂停计时器并等待当前更新结束。使用原配置执行 `docker compose stop gateway app`，备份并迁移需要保留的 MySQL 数据，再执行 `docker compose down` 停止旧容器，保留数据卷（不要加 `-v`）。然后修改 `.env`，按原部署方式重新启动并恢复计时器。切换地址不会自动迁移数据；使用新 Redis 实例后用户需重新登录。

## HTTPS 入口

Compose 只将网关发布到 `127.0.0.1:8080`。将 `public_url` 的域名解析到服务器。外层 Nginx 配置示例：

```nginx
# 在 http 块内
map $http_upgrade $express_connection {
    default upgrade;
    ''      '';
}

# 在已有证书的 server 块内
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $express_connection;
    proxy_buffering off;
    proxy_request_buffering off;
    proxy_read_timeout 3600s;
    client_max_body_size 128m;
    access_log off;
}
```

入口必须覆盖 `X-Real-IP`。不要在公网暴露内部 `app:8080`。对所有加速地址关闭 CDN 缓存。默认 Cookie 仅通过 HTTPS 发送，本机调试 HTTP 时可暂时设 `secure_cookies: false`。

## 开通与接入

1. 在 `/` 输入 `sk-` 开头的密钥。服务通过 `GET /api/usage/token/` 读取 `data.user_quota.total_used`，不会误用令牌自身的 `data.total_used`。首次开通需要允许查询账户额度的密钥，免门槛或管理员授权除外。
2. 服务用 `GET /v1/models` 核验密钥状态。如果用量响应没有 `data.user_id`，则从 `GET /api/log/token` 中核对 `user_id`。无记录、缺少账户 ID 或记录相互矛盾时拒绝开通和转发。新密钥需先在原站完成一次调用；站点必须保留可查询的令牌日志。若限制 IP，需允许系统的查询和转发出口。
3. 达标后复制 `https://fast.example.com/<专属路径>/v1` 作为 Base URL。使用原有 API 密钥，同账户其他可核验的密钥无需单独绑定。未达标时，消费后再次登录可刷新用量快照。账户禁用、地址重置在下次鉴权时生效，不会断开已建立的流式连接。
4. 请求仅使用一种认证方式：优先使用 `Authorization: Bearer …`，也支持 `X-Api-Key`、`X-Goog-Api-Key` 或实时子协议。Nginx 只把核验后的凭据转交上游。日志中的成功率和耗时仅表示鉴权结果，不等于模型响应状态或速度。

`identity_ttl` 默认 60 秒。登录会主动复查，转发时仍由 New API 对实际密钥进行最终校验。Redis 保存短期会话、以 HMAC 索引的归属缓存和限流计数。数据库不可用或无法完成必要的校验时拒绝访问。

## 发布与自动更新

将项目推送至 GitHub，允许 Actions 写入 Packages。推送 `v1.0.0` 这样的版本标签后，工作流会在 Linux 上构建和测试，再发布 `ghcr.io/<所有者>/<仓库名>:latest` 和对应版本的镜像（名称小写，默认 linux/amd64）。

在已配置 `.env` 与 `config.yaml` 的 Linux 服务器上执行下列命令。需 systemd、flock 和 Docker Compose v2；私有镜像请预先以 root 身份登录 GHCR。

```sh
sudo sh deploy/enable-updates.sh ghcr.io/owner/uriexpress:latest
systemctl list-timers uriexpress-update.timer
journalctl -u uriexpress-update.service -n 50
```

首次立即拉取，之后约每 5 分钟检查。更新可能短暂中断正在进行的连接。失败时尝试恢复旧应用镜像，不回滚数据库。首次部署后请保留项目目录并定期备份 MySQL；镜像更新不替换本机配置、Compose 或脚本。停用自动更新：`sudo systemctl disable --now uriexpress-update.timer`。

## 开发验证

在 `web` 中执行 `npm ci` 和 `npm run build`。回到根目录使用 Go 1.26 执行 `go test ./...`、`go vet ./...`、`go build .`。测试使用隔离的 SQLite、内存 Redis 和模拟 New API，不使用线上凭据。安装 Python Playwright 和 Chromium 后，执行 `BROWSER_TEST=1 go test -count=1 -run TestBrowser ./internal/express` 验证桌面和移动端。
