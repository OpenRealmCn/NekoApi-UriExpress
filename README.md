# UriExpress

为同一 New API 账户的有效密钥分配一个专属 Base URL。Go 服务负责开通、查询和鉴权；随附的 Nginx 将通过鉴权的 `/v1/*` 请求转发到已有加速地址或同机 New API 容器，支持 SSE、文件上传和 WebSocket。MySQL 只存本系统数据，无需读取 New API 数据库。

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
| `internal_http_origin` | `""` | 可选，仅部署文件可指定一台允许通过 HTTP 连接的同机 New API 容器 |
| `minimum_usage` | `100` | 开通所需的账户累计消费，按整数美元配置，0 免门槛 |
| `quota_per_unit` | `500000` | 每美元对应的额度单位，需与站点设置一致 |
| `requests_per_minute` | `120` | VIP 1 每分钟上限，0 表示不限 |
| `daily_request_limit` | `0` | VIP 1 每日请求上限，0 表示不限 |
| `vip_tiers` | `[]` | VIP 2 起的附加档位，默认不预设任何高等级 |

查询和转发必须对应同一套 New API 账户。不要将回源地址指向对外域名。若已有加速域名允许用户绕过网关直连，需在该域名入口限制仅允许本服务出口访问。

```sh
docker compose up -d --build --wait
docker compose ps
curl -fsS "http://$(docker compose port gateway 8081)/healthz"
```

首次启动会创建数据表和管理员。直接访问 `/admin`（公开页面不显示后台入口），使用 `.env` 中的 `INITIAL_ADMIN_USERNAME` 与 `INITIAL_ADMIN_PASSWORD` 登录。初始化后修改这两个变量不会重置管理员。`config.yaml` 必须允许容器 UID 65532 读取；`.env` 应仅对部署账户可读。

## 会员与系统设置

**管理后台 → 系统设置 → 站点品牌** 支持修改名称、Logo、公告和主题颜色，编辑时可预览，保存后在线页面会自动更新。名称最长 32 字；上传不超过 5 MB 的 PNG、JPG 或 WebP，浏览器会等比缩小并转成 PNG，保存后用作导航图标和网站图标。公告为最多 240 字的纯文本，留空隐藏；访客关闭后，同一标签页内不会重复显示相同公告。主题默认蓝色，深浅模式会自动调整文字和按钮的对比度。文件默认值见 `config.example.yaml` 的 `branding` 段，旧配置无需补齐。首页列车支持暂停和系统减少动态效果设置。

在 **管理后台 → 系统设置** 中编辑 VIP 1，或点“添加等级”逐档填写消费门槛（整数美元）、每分钟请求数及每日请求数。首档门槛同时决定开通资格，最多 20 档，门槛须严格递增。系统匹配账户累计消费达到的最高档。手动授权但消费不足的账户按 VIP 1 执行。账户管理中的自定义 RPM 优先于会员 RPM，留空恢复跟随等级；设置为 0 仅取消分钟上限。

- 同一账户所有密钥共用额度。北京时间整分钟重置分钟用量，每天 00:00 重置日用量。通过鉴权即计一次，包括查询模型、流式请求和 WebSocket 握手，后续数据帧不重复计数。上游失败不退还次数。鉴权失败和被限流的请求不计数，超限返回 `429` 和 `Retry-After` 秒数。
- 登录时重新获取消费快照；转发时，具备查询权限的密钥在归属缓存更新后可触发升级。用户控制台展示当前等级、实际限额、今日已用与剩余次数、下一档进度。重置地址、换密钥、修改等级、重启 Redis 不会清空 MySQL 中的已用次数。
- “保存并应用”将完整配置保存在本系统 MySQL 中，立即用于后续请求。打开的页面通过 `/api/config/stream` 接收公开规则更新，控制台每 30 秒刷新个人用量。反向代理需要允许 SSE 并禁用缓冲。新会话使用更新后的 Cookie 策略和时长。切换地址前需准备好域名、证书和反向代理；查询与转发必须使用同一套账户。修改站点或安全设置需要验证当前管理员密码。
- `config.yaml` 提供启动默认值，后台设置优先，不改写只读挂载文件。点“恢复文件配置”可撤销后台覆盖并恢复启动时载入的默认值。直接修改文件后执行 `docker compose up -d --force-recreate --no-deps app gateway`；若存在后台覆盖，还需恢复文件配置。数据库连接、端口与部署密钥仍由 `.env` 管理。

升级旧版时请备份 MySQL，并将 `app` 和 `gateway` 一起更新。旧配置自动沿用原开通条件与 RPM，只启用 VIP 1，每日不限。首次升级会新增设置表和账户计数字段，新计数从升级时开始。默认部署为单个应用实例。

## 1Panel 同机直连 New API

适用于加速线路在 UriExpress **入口之前**的部署，例如 `客户端 → EdgeOne → 香港 CN2 → frp/KCP → 洛杉矶 OpenResty → UriExpress → 同机 New API`。保留分发域名、证书和 frp 入口，不再需要单独的公网 `/v1` 反代域名。OpenResty 仍将完整路径交给 UriExpress，只有网关鉴权通过后才会去掉专属前缀、转发到 `/v1/*`。不要把加速上游指回分发域名或网关端口。

1. 在 1Panel 查看 New API 容器所在的**自定义网络**、唯一的网络别名和**容器内部**监听端口。也可在宿主机执行以下只读命令，将 `NEW_API_CONTAINER` 换成实际容器名。下文以网络 `1panel-network`、别名 `new-api`、容器内端口 `3000` 为例，不要照搬未知值。

   ```sh
   docker ps --format 'table {{.Names}}\t{{.Networks}}\t{{.Ports}}'
   docker inspect -f '{{range $net, $v := .NetworkSettings.Networks}}{{$net}} {{json $v.Aliases}}{{println}}{{end}}' NEW_API_CONTAINER
   ```

2. 将新版 `compose.yaml`、`deploy/compose/` 与对应的应用及网关镜像一起更新。先保留原来的三个 URL，在 `.env` 加一行 `NEWAPI_NETWORK=1panel-network`，在 `config.yaml` 加一行 `internal_http_origin: http://new-api:3000`，均为顶层设置。只让 `app` 与 `gateway` 加入已有网络。请选择可信、无重名服务的网络；若 1Panel 网络还有其他租户或同名服务，可只给 New API 和 UriExpress 共用一个独立的 Docker 网络。MySQL、Redis 无需加入它。

3. 在项目目录用新版源码重建两个服务。使用已发布镜像时，确认 `URIEXPRESS_IMAGE` 指向含此功能的版本，先拉取它并将 `--build` 换成 `--no-build`。

   ```sh
   docker compose config --quiet
   docker compose up -d --build --force-recreate --no-deps --wait app gateway
   docker compose exec -T app wget -T 5 -q -O /dev/null http://new-api:3000/api/status
   docker compose exec -T gateway wget -T 5 -q -O /dev/null http://new-api:3000/api/status
   ```

4. 两条 `wget` 都成功后，刷新 **管理后台 → 系统设置 → 站点与线路**，点“查询和转发都走内网”（v1.1.0 为“使用容器直连”），核对以下设置，输入当前管理员密码并保存。若保留 HTTPS 查询地址，选“仅转发走内网”或手动填写加速上游。对外地址保持现有值。首次安装也可以直接在 `config.yaml` 写入这三个字段。

   ```yaml
   public_url: https://fast.example.com
   newapi_url: http://new-api:3000
   accelerated_url: http://new-api:3000/v1
   ```

5. 使用现有账户重新登录，并在客户端用原来的专属地址刷新模型列表、测试流式请求。成功后再停用旧的 `/v1` 反代。若异常，先在后台把两个上游换回原 HTTPS 地址并保存，再移除内网设置。不要在数据库仍保存内网地址时先清空 `internal_http_origin`，否则启动校验会拒绝未授权的 HTTP 回源。

`127.0.0.1` 指向发起连接的一方。宿主机上的 OpenResty 可以用 `http://127.0.0.1:49212`（示例 `GATEWAY_PORT=49212`）访问网关。桥接网络内的 OpenResty 若与网关同网，可改用网关唯一容器名及容器端口 `8081`。容器内的 `app` 和 `gateway` 则用 New API 的网络别名，不能用自己的回环地址。详情见 [Docker Compose 网络](https://docs.docker.com/compose/how-tos/networking/)。

### 保存内网地址时提示需要 HTTPS

保存时只校验地址，不探测容器。若后台没有“可用内网地址”，用 `docker compose exec -T app grep '^internal_http_origin:' /app/config.yaml` 确认实际挂载的配置。该设置不属于后台覆盖项，无需“恢复文件配置”。修改 `.env` 或挂载文件后请重建容器；仅执行自动更新脚本可能因为镜像未变而跳过重建。

如果两边网络都有 `mysql`、`redis` 这样的同名服务，建议建立单独的桥接网络。例：已有 New API 容器名为 `nekoapi`，内部监听 `3000`：

```sh
docker network create uriexpress-nekoapi
docker network connect uriexpress-nekoapi nekoapi
```

设置 `NEWAPI_NETWORK=uriexpress-nekoapi` 和 `internal_http_origin: http://nekoapi:3000`。在原部署目录用当前运行镜像重建，避免误用本地默认镜像。确认已同步新版 `compose.yaml` 和 `deploy/compose/network-shared.yaml`，且 `GATEWAY_PORT` 保留原值。

```sh
export URIEXPRESS_IMAGE="$(docker inspect -f '{{.Config.Image}}' "$(docker compose ps -q app)")"
docker compose config --quiet
docker compose up -d --no-build --pull never --no-deps --force-recreate --wait app gateway
docker compose exec -T gateway wget -T 5 -S -O /dev/null http://nekoapi:3000/api/status
```

`docker network connect` 只对当前容器生效。要在 New API 容器**重建**后保持连接，请在 New API 自己的 Compose 文件中保留原有网络，再为该服务追加 `uriexpress-nekoapi`，并在顶层 `networks` 中将它声明为 `external: true`。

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

## 自定义网关端口

网关默认绑定宿主机 `127.0.0.1:8080`。如果端口已被占用，在项目根目录的 `.env` 中设置 `GATEWAY_PORT=18080`，也可以换成其他空闲端口。容器内网关仍监听 `8081`。

使用 v1.0.0 的部署文件时，先将 `deploy/compose/app.yaml` 中 `gateway.ports` 的映射替换为 `- "127.0.0.1:${GATEWAY_PORT:-8080}:8081"`。只更新镜像不会修改服务器上的 Compose 文件。

首次部署按上方命令启动。如果应用已在运行，沿用部署时的 `URIEXPRESS_IMAGE`，只重建网关：

```sh
docker compose up -d --no-deps --force-recreate --wait gateway
docker compose port gateway 8081
curl -fsS http://127.0.0.1:18080/healthz
```

此时 `docker compose port` 应输出 `127.0.0.1:18080`。将宿主机 Nginx 的 `proxy_pass` 改为 `http://127.0.0.1:18080`，检查并重载配置。

## HTTPS 入口

将 `public_url` 的域名解析到服务器。以下宿主机 Nginx 示例使用默认端口 `8080`，修改 `GATEWAY_PORT` 后请替换为对应端口：

```nginx
# 在 http 块内
map $http_upgrade $express_connection {
    default upgrade;
    ''      '';
}

# 在对外的 HTTP 入口跳转，避免通过明文连接提交密钥或密码
server {
    listen 80;
    server_name fast.example.com;
    return 308 https://fast.example.com$request_uri;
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

入口必须覆盖 `X-Real-IP`。不要在公网暴露内部 `app:8080`。对所有加速地址和 `/api/*` 关闭 CDN 缓存，原样转发请求的 `Cookie` 和响应的 `Set-Cookie`。默认 Cookie 仅通过 HTTPS 发送，本机调试 HTTP 时可暂时设 `secure_cookies: false`。

如果后台登录后又回到登录页，在浏览器的网络面板中检查 `POST /api/admin/login` 和紧随其后的 `GET /api/admin/overview`。登录返回 `401` 表示用户名或密码不正确；登录返回 `204` 但概览返回 `401` 表示会话未生效。请检查当前网址是否为 HTTPS、浏览器是否允许该站点使用 Cookie，以及反向代理是否保留了 `uri_admin`。排查时只需查看 Cookie 名称，无需复制其值。

## 开通与接入

1. 在 `/` 输入 `sk-` 开头的密钥。服务通过 `GET /api/usage/token/` 读取 `data.user_quota.total_used`，不会误用令牌自身的 `data.total_used`。首次开通需要允许查询账户额度的密钥，免门槛或管理员授权除外。
2. 服务用 `GET /v1/models` 核验密钥状态。如果用量响应没有 `data.user_id`，则从 `GET /api/log/token` 中核对 `user_id`。无记录、缺少账户 ID 或记录相互矛盾时拒绝开通和转发。新密钥需先在原站完成一次调用；站点必须保留可查询的令牌日志。若限制 IP，需允许系统的查询和转发出口。
3. 达标后复制 `https://fast.example.com/<专属路径>/v1` 作为 Base URL。使用原有 API 密钥，同账户其他可核验的密钥无需单独绑定。未达标时，消费后再次登录可刷新用量快照。账户禁用、地址重置在下次鉴权时生效，不会断开已建立的流式连接。
4. 请求仅使用一种认证方式：优先使用 `Authorization: Bearer …`，也支持 `X-Api-Key`、`X-Goog-Api-Key` 或实时子协议。Nginx 只把核验后的凭据转交上游。日志中的成功率和耗时仅表示鉴权结果，不等于模型响应状态或速度。

**验证连接**：浏览器打开专属地址（`/v1` 或 `/v1/`）会跳转到接入指南；普通命令行请求会看到 JSON 说明。这两种访问都不验证账户。请在客户端刷新模型列表，或设置 `BASE_URL`（控制台复制的完整地址，含 `/v1`）和 `NEW_API_KEY`（同一账户的有效密钥）后执行：

```sh
curl -i "$BASE_URL/models" -H "Authorization: Bearer $NEW_API_KEY"
```

返回 `200` 和模型列表表示接入成功。未携带密钥时返回 `401`。如果客户端自动拼接 `/v1`，配置时去掉末尾的 `/v1`，确保实际请求路径为 `/<专属路径>/v1/models`。

`identity_ttl` 默认 60 秒。登录会主动复查，转发时仍由 New API 对实际密钥进行最终校验。Redis 保存短期会话、以 HMAC 索引的归属缓存和登录验证限流计数；会员的分钟与每日计数在 MySQL 中一次性检查并更新。数据库不可用或无法完成必要的校验时拒绝访问。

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
