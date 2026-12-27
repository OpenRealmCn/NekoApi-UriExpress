# UriExpress

按 New API 账户的累计消费分配专属加速链接。每条链接只需复制一次，例如 `https://fast.example.com/myapp/`。账户下的有效密钥可共用全部链接，网关按请求自动匹配管理员开放的 `/v1`、`/v2` 和 `/api`。Go 服务负责开通、查询和鉴权；随附的 Nginx 负责转发，支持 SSE、文件上传和 WebSocket。MySQL 只存本系统数据，无需读取 New API 数据库。

## 旧版升级

1. 暂停自动更新，等当前更新结束。备份 MySQL、`.env` 和 `config.yaml`，在后台记下**当前生效**的查询和转发地址。将 `compose.yaml`、`deploy/`、`app` 和 `gateway` 一起升级。
2. `config.yaml` 中的 `newapi_url` 与 `accelerated_url` 默认是一组获准地址。配置 `internal_http_origin` 后，还允许仅转发走内网或查询与转发都走内网。其他组合（包括已保存在后台的地址）须在启动前逐对登记，否则启动或保存会被拒绝。例如：

   ```yaml
   trusted_upstreams:
     - newapi_url: https://api.example.org
       accelerated_url: https://backup.example.org/v1
   ```

3. **只登记同一账户库的线路**。首次升级会将数据库绑定到 `account_realm`，留空时使用文件中转为小写的 `newapi_url`。以后修改文件中的查询域名时，应显式保留原标识。切换到另一套账户库须使用独立的 UriExpress 数据库和密钥。
4. 使用远端数据库时先核对 [TLS 和 Redis 认证](#连接已有实例)，有容器反代时核对 [gateway_ingress](#https-入口)。将使用 URL 参数传密钥的客户端改为请求头；如旧日志中留有密钥，请轮换对应密钥并清理相关日志。
5. 执行 `docker compose config --quiet`，按部署方式重建两个服务，确认健康检查和模型列表正常。首次升级后用户和管理员都需重新登录；已有专属地址和计数保留。启用自动更新前请按下文安装验签工具。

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
| `link_limit` | `1` | VIP 1 的链接总数，范围 1–50 |
| `custom_limit` | `0` | 总数中可自定义前缀的数量，0 表示关闭 |
| `reset_cooldown` | `24h` | 同一条链接两次重置的间隔 |
| `forwarding` | 见下方 | 各路径开关及每个账户的独立上限，默认仅开放 `/v1` |
| `public_endpoints` | 见[公开接口与余额查询](#公开接口与余额查询) | 匿名查询白名单、IP 限流、公开缓存及余额查询计数规则 |
| `vip_tiers` | `[]` | VIP 2 起的附加档位，默认不预设任何高等级 |

查询和转发必须对应同一套 New API 账户。不要将回源地址指向对外域名。若已有加速域名允许用户绕过网关直连，需在该域名入口限制仅允许本服务出口访问。

```sh
docker compose up -d --build --wait
docker compose ps
curl -fsS "http://$(docker compose port gateway 8081)/healthz"
```

首次启动会创建数据表和管理员。直接访问 `/admin`，使用 `.env` 中的 `INITIAL_ADMIN_USERNAME` 与 `INITIAL_ADMIN_PASSWORD` 登录。在后台修改密码后，所有管理员会话都会失效。确认新密码可用后，从 `.env` 移除初始密码并重建 `app`。初始化后修改环境变量不会重置管理员。`config.yaml` 必须允许容器 UID 65532 读取；`.env` 应仅对部署账户可读。

## 会员与系统设置

**管理后台 → 系统设置 → 站点品牌** 支持修改名称、Logo、公告和主题颜色，编辑时可预览，保存后在线页面会自动更新。名称最长 32 字；上传不超过 5 MB 的 PNG、JPG 或 WebP，浏览器会等比缩小并转成 PNG，保存后用作导航图标和网站图标。公告为最多 240 字的纯文本，留空隐藏；访客关闭后，同一标签页内不会重复显示相同公告。主题默认蓝色，深浅模式会自动调整文字和按钮的对比度。文件默认值见 `config.example.yaml` 的 `branding` 段，旧配置无需补齐。首页列车支持暂停和系统减少动态效果设置。

在 **管理后台 → 系统设置** 中编辑 VIP 1，或点“添加等级”逐档填写消费门槛（整数美元）、每分钟请求数及每日请求数。首档门槛同时决定开通资格，最多 20 档，门槛须严格递增。系统匹配账户累计消费达到的最高档。手动授权但消费不足的账户按 VIP 1 执行。账户管理中的自定义 RPM 优先于会员 RPM，留空恢复跟随等级；设置为 0 仅取消分钟上限。

- 同一账户所有链接和密钥共用额度。北京时间整分钟重置分钟用量，每天 00:00 重置日用量。普通请求通过鉴权即计一次，包括查询模型、流式请求和 WebSocket 握手，后续数据帧不重复计数。上游失败不退还次数。鉴权失败和被限流的请求不扣会员次数，超限返回 `429` 和 `Retry-After` 秒数。匿名公开查询和默认的余额查询另按 IP 限流。
- 登录时重新获取消费快照；转发时，具备查询权限的密钥在归属缓存更新后可触发升级。没有查询权限的密钥可以使用已开通的链接，但看不到账户消费、会员详情和用量统计，也不能管理链接。重置地址、换密钥、修改等级、重启 Redis 不会清空 MySQL 中的已用次数。
- “保存并应用”将完整配置保存在本系统 MySQL 中，立即用于后续请求。打开的页面通过 `/api/config/stream` 接收公开规则更新，控制台每 30 秒刷新个人用量。反向代理需要允许 SSE 并禁用缓冲。新会话使用更新后的 Cookie 策略和时长。切换地址前需准备好域名、证书和反向代理；查询与转发必须使用同一套账户。修改站点或安全设置需要验证当前管理员密码。
- `config.yaml` 提供启动默认值，后台设置优先，不改写只读挂载文件。点“恢复文件配置”可撤销后台覆盖并恢复启动时载入的默认值。直接修改文件后执行 `docker compose up -d --force-recreate --no-deps app gateway`；若存在后台覆盖，还需恢复文件配置。数据库连接、端口与部署密钥仍由 `.env` 管理。

### 加量付费权益

未配置任何启用的支付通道时，会员等级、RPM、每日次数和链接上限与原来完全一致。配置通道并上架商品后，用户可在控制台购买周期订阅或加量包。系统先消耗免费/VIP 次数，用尽后再按最早到期的订阅、然后加量包扣减额外次数。生效中的订阅可提高 RPM 和链接上限。网关在请求完成后按 `$request_length + $bytes_sent` 异步上报流量，应用在 Redis 中原子扣减并写入 MySQL。

支付通道兼容国内易支付和 GMPay Edge 等 EPay 接口，支持 `alipay`、`wxpay`、`qqpay`、`usdt`，以及 GMPay Edge 的 `asset.network` 格式（例如 `usdt.trc20`）。GMPay Edge 通道填写 `usdt` 时会打开统一收银台，由用户选择币种和网络。到账只以 `notify_url` 验签和服务器查单为准，不信任浏览器 `return_url`。订单号 `out_trade_no` 唯一，回调重复通知不会重复入账。待支付订单按全局或通道级超时分钟数关闭；超时后管理员仍可手动查单，迟到的链上付款可以补入账。

会员档可设置加量减免百分比，0 或留空表示原价。下单时由服务器按当前 VIP 计算应付金额，并快照原价、折扣、升级抵扣和应付金额。从较低档订阅升级到更高档时：新剩余额度 = max(0, 新档额度 − 旧档已用)；旧订阅标记为已升级。价格抵扣按旧订阅实付金额的剩余时长比例计算，先计 VIP 折扣再扣抵扣，应付最低为 0。未用完的付费额度不结转，到期失效。订阅和加量包均不支持退款。

### 链接名额与自动转发

**系统设置 → 会员等级** 可逐档设置链接总数和自定义前缀名额。例如总数 5、自定义 2，最多可有 5 条链接，其中至多 2 条自定义。首次开通自动生成一个随机前缀。用户可新增、删除或单独重置链接，最后一条只能重置。自定义前缀全站独占，支持 3–24 位小写字母、数字和中划线，首尾须为字母或数字；重置须改名或改用随机前缀。重置、删除立即停止该前缀的新请求，其他链接继续有效。降低名额时按创建顺序暂停超额链接，前缀仍保留，恢复名额后自动可用。

**系统设置 → 转发路径** 可全站统一为每个账户设置各路径 RPM 和每日次数。它们与 VIP 或单独设置的账户总上限同时生效，0 只取消对应限制。保存时需验证管理员密码。下面是可选的 `config.yaml` 示例：

```yaml
vip_tiers: # VIP 2 起；VIP 1 在顶层设置
  - minimum_usage: 200
    requests_per_minute: 300
    daily_request_limit: 10000
    link_limit: 5
    custom_limit: 2
forwarding:
  - {path: /v1, enabled: true,  rpm: 0,  daily_limit: 0}
  - {path: /v2, enabled: true,  rpm: 40, daily_limit: 1000}
  - {path: /api, enabled: false, rpm: 10, daily_limit: 100}
```

| 客户端实际请求 | 转发到上游 | 计入路径 |
| --- | --- | --- |
| `/myapp/v1/chat/completions` | `/v1/chat/completions` | `/v1` |
| `/myapp/v2/models` | `/v2/models` | `/v2` |
| `/myapp/models` | `/v1/models`，若关闭 `/v1` 且开启 `/v2` 则为 `/v2/models` | 实际转发的版本 |
| `/myapp/api/status` | 启用 `/api` 后转发为 `/api/status` | 带密钥计入 `/api`，获准的匿名查询按 IP 限流 |
| `/myapp/api/usage/token/` | 启用 `/api` 后转发为 `/api/usage/token/`，需同账户密钥 | 默认只按 IP 限流 |
| `/myapp/api/user/self` | 仅启用 `/api` 后转发为 `/api/user/self` | `/api` |

显式请求已关闭的版本会返回 `404`，不会改投其他版本。仅 `models`、`chat/completions`、`responses` 等常用模型接口会自动补版本。`/api` 必须显式指定；开启后整个专属前缀下的 `/api` 都可转发，除下方明确允许的匿名查询外，网关验证密钥归属，上游判断具体权限。站点自身 `/api/*` 保持独立。`accelerated_url` 仍按原格式以 `/v1` 结尾，网关取其协议、主机和端口，实际转发路径取自请求。上游也需支持相应接口。

**旧版升级**：同步升级 `app` 和 `gateway`。首次启动会自动导入原有随机前缀及重置时间，保留已用次数。原来配置为 `/<随机前缀>/v1` 的客户端可以继续使用。旧配置默认每档 1 条链接、0 条自定义、仅开放 `/v1`，无须先改文件。当前部署按单个应用实例设计。

### 公开接口与余额查询

在 **管理后台 → 系统设置 → 转发路径** 开启 `/api`。在 **公开接口与余额查询** 中打开「允许免密钥访问公开接口」，勾选需要的接口，输入当前管理员密码后保存。匿名访问默认关闭；可选范围固定，不能把账户、日志或管理接口加入白名单。实际支持的接口和返回内容由上游决定。保存后新请求和接入指南立即应用新规则。

将 `BASE_URL` 设为控制台复制的专属地址（例如 `https://fast.example.com/myapp/`），`NEW_API_KEY` 设为该账户的有效密钥：

```sh
# 已开放站点状态时，直接查询，无需密钥
curl -i "${BASE_URL%/}/api/status"

# 查询这把密钥的余额，有权限时同一响应也会返回账户余额
curl -i "${BASE_URL%/}/api/usage/token/" -H "Authorization: Bearer $NEW_API_KEY"
```

- **公开查询**：只允许有效链接下的指定 `GET` 路径。`/myapp/api` 是前缀，`/myapp/status` 不会补上 `/api`。若客户端发送密钥，按普通请求验证、计数，密钥无效时不会改为匿名查询。
- **余额查询**：始终验证同账户密钥，支持带或不带末尾 `/`。`data.total_available` 是密钥剩余额度，`data.unlimited_quota` 为真表示密钥不限额。有账户额度查询权限时，`data.user_quota.total_available` 为账户余额。控制台将额度除以 `quota_per_unit` 显示金额，展示的是本次验证时的快照，重新验证可更新。两项余额不可相加。
- **旧客户端**：启用 `/v1` 后，支持 `GET /v1/dashboard/billing/subscription` 和 `GET /v1/dashboard/billing/usage`；省略 `/v1` 时也会补齐。两者同样需要同账户密钥，适用余额查询的计数规则。
- **限流**：`public_endpoints.balance_exempt` 默认开启。匿名查询与上述余额查询共用每个 IP 每 60 秒 60 次的限额（`rpm_per_ip`），不扣 VIP 和路径次数。缓存命中也计入 IP 限额。关闭「余额查询仅按 IP 限流」后，余额查询恢复普通计数。入口反代需传递可信的真实客户端 IP，见 [HTTPS 入口](#https-入口)。
- **缓存**：Redis 默认缓存 30 秒（`cache_seconds: 0` 关闭），仅适用于无参数、允许缓存且成功的匿名 JSON 响应。每次访问都会检查链接、账户状态及开关。余额响应不进入公开缓存。请在 EdgeOne 等 CDN 关闭专属路径的缓存。

文件默认值及预选接口见 [config.example.yaml](config.example.yaml) 的 `public_endpoints` 段。已有部署不必手动补齐这一段。

## 1Panel 同机直连 New API

适用于加速线路在 UriExpress **入口之前**的部署，例如 `客户端 → EdgeOne → 香港 CN2 → frp/KCP → 洛杉矶 OpenResty → UriExpress → 同机 New API`。保留分发域名、证书和 frp 入口，不再需要单独的公网 `/v1` 反代域名。OpenResty 仍将完整路径交给 UriExpress，只有网关鉴权通过后才会去掉专属前缀、转发到已启用的接口。不要把加速上游指回分发域名或网关端口。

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

- 地址填容器可访问的 `主机名:端口`，不带协议。`127.0.0.1` 指向应用容器自身。Compose 远端模式默认启用 TLS 并校验证书和主机名。旧 `.env` 中的显式 `false` 仍然生效，仅在可信的隔离内网中按需关闭对应的 TLS 选项。
- MySQL 请先创建 UriExpress 专用数据库，授予业务账号读写、建表、修改表结构和管理索引的权限。`MYSQL_ROOT_PASSWORD` 只用于本地容器，远端模式可删除。
- Redis 需要 6.2 或更高版本，允许 `GETEX` 和限流使用的 Lua 脚本。远端实例必须设置 `REDIS_PASSWORD`；使用默认用户时 `REDIS_USERNAME` 留空。`REDIS_DB` 默认为 `0`。

**1Panel Redis 报 `NOAUTH`**：`REDIS_MODE=remote` 时不会创建 `uriexpress-redis-1`。若现有 Redis 在 `1panel-network`、容器名为 `redis`，可设 `NEWAPI_NETWORK=1panel-network`、`REDIS_ADDR=redis:6379`，并将 `REDIS_PASSWORD` 改为该实例实际密码。密码包含 `$`、`#` 或空格时用单引号包裹。`WRONGPASS` 表示凭据被拒绝，请核对目标实例、密码和 ACL 用户名。`app` 启动时必须先通过 Redis 检查，否则网关随后也会报 `app could not be resolved` 或 `no live upstreams`。

修改后在部署目录执行以下命令。使用发布镜像时先 `export URIEXPRESS_IMAGE=ghcr.io/组织名/仓库名:版本`，换成已拉取的实际镜像，尤其不要误用更新失败后的 `uriexpress:previous`。此处只重建应用和网关，要求数据库与 Redis 已在运行。

```sh
unset REDIS_USERNAME REDIS_PASSWORD  # 清除当前 shell 中可能覆盖 .env 的值
docker compose config --quiet && docker compose up -d --no-build --pull never --no-deps --force-recreate --wait --wait-timeout 90 app gateway
docker compose ps -a app gateway
curl -sS -o /dev/null -w 'healthz: %{http_code}\n' "http://$(docker compose port gateway 8081)/healthz"
```

两个容器均为 `healthy` 且 `/healthz` 返回 `204` 就表示应用、数据库和缓存可用。查询和转发还需要实际的上游地址。先在文件中登记组合并重建服务，再在后台「站点与线路」选择获准的地址。已有后台配置优先于文件。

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

# 客户端必须直接使用 HTTPS。明文入口只引导网页访客到首页。
server {
    listen 80;
    server_name fast.example.com;
    access_log off;
    if ($request_method != GET) { return 400; }
    return 302 https://fast.example.com/;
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

入口必须覆盖 `X-Real-IP`。网关默认只信任默认路由的宿主桥接 IP；容器反代请在 `config.yaml` 用 `gateway_ingress: ["172.20.0.5"]` 指定实际上一跳的固定 IP，`[]` 禁用转发 IP。Compose 中应用只接受经认证的网关流量及健康检查，`trusted_proxies` 只用于独立运行 Go 服务。不要公开 `app:8080`。

对加速地址和 `/api/*` 关闭 CDN 缓存。控制台接口需保留 Cookie；加速转发会剥离 Cookie 和上游 `Set-Cookie`，限制网页嵌入及活动文档。逐层检查 CDN、反向代理和错误日志，避免记录原始请求行、专属路径、查询串或认证头。默认 Cookie 仅通过 HTTPS 发送；仅本地调试可设置 `allow_local_http: true` 和 `secure_cookies: false`。

如果后台登录后又回到登录页，在浏览器的网络面板中检查 `POST /api/admin/login` 和紧随其后的 `GET /api/admin/overview`。登录返回 `401` 表示用户名或密码不正确；登录返回 `204` 但概览返回 `401` 表示会话未生效。请检查当前网址是否为 HTTPS、浏览器是否允许该站点使用 Cookie，以及反向代理是否保留了 `uri_admin`。排查时只需查看 Cookie 名称，无需复制其值。

## 开通与接入

1. 在 `/` 输入 `sk-` 开头的密钥。服务通过 `GET /api/usage/token/` 读取 `data.user_quota.total_used`，不会误用令牌自身的 `data.total_used`。首次开通需要允许查询账户额度的密钥，免门槛或管理员授权除外。
2. 服务用 `GET /v1/models` 核验密钥状态。如果用量响应没有 `data.user_id`，则从 `GET /api/log/token` 中核对 `user_id`。无法确认唯一账户时拒绝开通和转发。若限制 IP，需允许系统的查询和转发出口。
3. 达标后复制 `https://fast.example.com/<专属前缀>/` 作为 Base URL。使用原有 API 密钥，同账户其他可核验的密钥无需单独绑定。未达标时，消费后再次登录可刷新用量快照。账户禁用、地址重置在下次鉴权时生效，不会断开已建立的流式连接。
4. 请求仅使用一种认证方式：优先使用 `Authorization: Bearer …`，也支持 `X-Api-Key`、`X-Goog-Api-Key` 或实时子协议。禁止在 URL 参数中传递密钥（包括 `key`、`api_key`、`access_token`）。Nginx 只把核验后的凭据转交上游。日志中的成功率和耗时仅表示鉴权结果，不等于模型响应状态或速度。

**新密钥激活**：若上游未直接返回账户 ID，且令牌用量明确为零、日志为空、能找到可用的对话模型，页面会显示模型与条款。用户可自行调用，或勾选同意后确认代发。只有后者会向查询站点的 `/v1/chat/completions` 发送一次 `hi`，参数为 `max_tokens: 1`、`n: 1`、`stream: false`，实际费用由上游决定。服务不保存明文密钥。确认凭据 5 分钟有效，绑定密钥、站点、配置版本及模型。Redis 按密钥防重复提交 24 小时，超时也不自动重发。若日志尚未出现，请稍后重新验证；即使激活成功也须满足开通条件。若站点不提供令牌日志且不返回账户 ID，则无法验证归属。

**验证连接**：浏览器打开专属地址会跳转到接入指南；普通命令行请求会看到 JSON 说明。这两种访问都不验证账户。请在客户端刷新模型列表，或设置 `BASE_URL`（控制台复制的完整地址）和 `NEW_API_KEY`（同一账户的有效密钥）后执行：

```sh
curl -i "${BASE_URL%/}/models" -H "Authorization: Bearer $NEW_API_KEY"
```

在开启模型接口且上游支持模型列表的情况下，返回 `200` 和模型列表表示接入成功。未携带密钥时返回 `401`。若客户端自带版本号，不必手动追加。

`identity_ttl` 默认 60 秒。登录会主动复查，转发时仍由 New API 对实际密钥进行最终校验。应用在复查时确认密钥已失效后，注销该密钥的所有控制台会话。上游撤销不会主动推送到本系统；如需立即停用整个账户，请在后台禁用。管理员停用账户或重置全部链接会使该账户已有会话失效，用户自行重置单条链接不会退出登录。

Redis 保存短期会话、以 HMAC 索引的归属缓存和验证限流计数；会员的分钟与每日计数在 MySQL 中一次性检查并更新。每条专属路径每 60 秒最多允许 180 次归属缓存未命中的转发验证，`identity_ttl: 0s` 时每次都计入。每个应用实例同时最多执行 32 次上游核验、2 次密码哈希，维持 512 个公开配置订阅。超过这些限制可能返回 `429`，与会员额度分开计算。

## 发布与自动更新

在 GitHub 为 `v*` 设置受保护的标签规则，限制发布权限。只有推送受保护的 `vX.Y.Z` 标签才会发布。工作流在 Linux 上构建和测试，将通过测试的镜像推送至 `ghcr.io/<所有者>/<仓库名>:vX.Y.Z`（小写，linux/amd64），用 GitHub Actions 身份对摘要签名，再更新 `latest`。基础镜像和 Actions 已固定到摘要或提交，升级时需一并复核更新。

**推送 `main` 或手动运行工作流只做测试。** 如果 Actions 显示绿色但 `publish` 是 `Skipped`，服务器仍会拉到上一次发布的镜像。发布步骤：

1. 在仓库 **Settings → Rules → Rulesets → New tag ruleset** 新建规则，目标为 `v*`，设为 `Active`。将发布人员加入可绕过规则的名单，限制其他人创建、更新和删除版本标签。
2. 在开发机确认当前提交已通过测试，再把该提交推为未使用的版本标签，例如 `git push origin HEAD:refs/tags/v1.2.0`。推送标签会触发发布，已启用自动更新的服务器随后会拉取新镜像。
3. 查看该**标签**的 Actions 运行，确认 `publish` 成功。首次更换更新脚本时，按[旧版升级](#旧版升级)同步服务器上的部署文件。已发布的旧镜像不会因为修改脚本而自动获得签名。

在已配置 `.env` 与 `config.yaml` 的 Linux 服务器上安装 systemd、flock、Docker Compose v2 和 Cosign 3。使用 root 管理的可信目录（如 `/opt/uriexpress`），确保目录及其父目录、部署脚本、Compose 文件和配置归 root 所有，不使用符号链接，组和其他用户不可写。私有镜像请预先以 root 身份登录 GHCR。

```sh
sudo chmod 600 .env
sudo sh deploy/enable-updates.sh ghcr.io/owner/uriexpress:latest
systemctl list-timers uriexpress-update.timer
journalctl -u uriexpress-update.service -n 50
```

首次立即拉取，之后约每 5 分钟检查。支持 `:latest`、`:vX.Y.Z` 或固定 `@sha256:…`。更新脚本验证同仓库 `release.yml` 版本标签签名后，按不可变摘要启动；验签失败时不启动新镜像。若两个服务健康且都在使用目标镜像，则跳过部署。

手动更新也要提供完整镜像名，将下面的 `owner/uriexpress` 换成实际仓库路径（全小写）：

```sh
sudo sh deploy/update.sh ghcr.io/owner/uriexpress:latest
echo "更新退出码：$?"
docker compose ps app gateway
```

看到“另一个更新任务正在运行”表示此次未检查镜像，可用 `journalctl -u uriexpress-update.service -n 30 --no-pager` 查看定时任务。“无需更新”表示两个容器都健康且与目标镜像一致。两者退出码均为 0。若验签失败，先核对版本标签的 `publish` 日志和目标摘要。

更新可能短暂中断连接。只有更新前两个服务健康、使用同一镜像且旧摘要可重新验签时，失败后才尝试回滚镜像。首次从旧版标签或未签名版本升级，请预先准备人工恢复方案。脚本不回滚数据库或 `.env`，也不更新本机配置、Compose 或脚本。停用自动更新：`sudo systemctl disable --now uriexpress-update.timer`。

## 开发验证

在 `web` 中执行 `npm ci` 和 `npm run build`。回到根目录使用 Go 1.26.12 或兼容的更高版本执行 `go mod verify`、`go test ./...`、`go vet ./...`、`go build .`。测试使用隔离的 SQLite、内存 Redis 和模拟 New API，不使用线上凭据。安装 Python Playwright 和 Chromium 后，执行 `BROWSER_TEST=1 go test -count=1 -run TestBrowser ./internal/express` 验证桌面和移动端。

没有 Docker 时，可将 `TEST_NGINX` 设为带 `auth_request` 和 `realip` 模块的 Nginx 可执行文件绝对路径，必要时用 `TEST_NGINX_CA` 指定本机 CA 文件，执行 `go test -count=1 -run '^TestNginxRelay$' ./internal/express`。测试只在回环地址启动服务，覆盖登录、上传、SSE、文件隔离和限流。`python3 deploy/test-update.py` 使用模拟的 Docker 和 Cosign 离线检查更新与回滚逻辑。
