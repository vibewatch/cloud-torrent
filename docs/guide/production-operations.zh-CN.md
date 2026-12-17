# 生产环境部署、安全加固与运维手册

**[English](production-operations.md)** · **[<- 设置与排障](settings-and-troubleshooting.zh-CN.md)** · **[安全策略](../../SECURITY.md)** · **[文档中心](../README.zh-CN.md)**

本手册涵盖将 Cloud Torrent 稳定、安全地投入生产环境所需的完整实践：防火墙与端口映射（BitTorrent + eD2K HighID + KAD 公网连通）、加固版 Docker Compose 与 `systemd` 配置、HTTPS 反向代理（Nginx / Caddy / Traefik）、原子零中断升级与回滚、备份与容灾恢复、监控告警与多渠道通知，以及低内存 VPS / 硬件转码调优。

---

## 1. 生产上线核对清单

在对外提供远程访问前，请逐项核实：

- [ ] **身份认证、OAuth/OIDC、反代 SSO 与邮箱邀请**：支持 4 种初始管理员 Bootstrap 方式：`--setup-mode`（日志输出 15 分钟一次性 Setup Token 浏览器引导）、`cloud-torrent auth reset-admin` 本机 CLI、`--auth-file`（`0600` 凭据文件支持 `pbkdf2-sha256$` 哈希）或 OIDC（`--oidc-provider`/`--oidc-issuer`/`--oidc-client-id`/`--oidc-client-secret`/`--public-url`/`--oidc-allowed-emails`）；支持可信反代 Forward-Auth（`--auth-proxy-header` + `--auth-proxy-secret`）及 Cloudflare Access RS256 JWKS（`--cf-access-team-domain` + `--cf-access-audience`）；管理员可在 **设置 → 家庭成员与安全** 按邮箱邀请亲友（支持匹配已验证邮箱直接社交登录或点 7 天一次性链接设密码激活）。
- [ ] **反代场景回环绑定与规范公网地址**：未开启认证时程序默认安全绑定 `127.0.0.1`。前置 Nginx / Caddy / Traefik 时配置 `--trusted-proxies`（默认 `127.0.0.1/32,::1/128`）与 `--public-url`（如 `https://cinema.example.com`），确保 OAuth 回调、M3U 签名流和移动端 60 秒配对码均使用唯一可信 HTTPS 域名。
- [ ] **锁定存储路径边界**：生产环境建议设置 `--allowed-roots` / `ALLOWED_STORAGE_ROOTS`（如 `/downloads,/media`）与 `--lock-storage-paths` / `LOCK_STORAGE_PATHS=true`，彻底防止 Web/API 将下载或媒体目录重定向到宿主机其他路径。
- [ ] **静态密钥加密与出站隔离**：`config/state/` 下的敏感配置（`integrations.json`、`fleet-nodes.json`、`sync-providers.json`）默认使用 AES-256-GCM 自动加密落盘（可通过 `STATE_ENCRYPTION_KEY` 或 `--state-key-file` 指定主密钥）；Fleet 联邦默认强制公网 IP 绑定（如需私网节点须显式配置 `--allow-private-fleet` 网段白名单），DLNA 投屏严格限定私网 LAN 设备。
- [ ] **三个互不重叠的存储卷**：将 `/config`、`/downloads` 与 `/media` 挂载为彼此独立的绝对目录；尽量将 `/downloads` 与 `/media` 放在**同一文件系统/存储卷**，使“整理并入库”通过硬链接瞬间零拷贝完成。
- [ ] **放行 P2P 防火墙端口**：同时放行/转发 `50007/tcp+udp`（BitTorrent）与 `50008/tcp+udp`（eD2K HighID TCP + KAD v2 UDP），以获得最佳全网连接度。
- [ ] **完备的 FFmpeg 与字体环境**：推荐使用官方 Docker 镜像（已预装 `ffmpeg`、`ffprobe`、`libass`、`font-dejavu`），或在宿主机安装上述依赖，以启用容器探测、多音轨 HLS、12 帧预览与兼容转码。
- [ ] **健康检查与低磁盘告警**：接入 `/healthz`、`/readyz` 探针，并在 **设置 -> 集成与通知** 中启用低磁盘阈值通知。
- [ ] **定时备份 `/config` 与版本化部署模板**：每日定时备份 `/config` 目录（核心为 `cloud-torrent.json`、`media-library.json` 与 `state/`），生产部署可直接复用仓库内 [`deploy/docker-compose.yml`](../../deploy/docker-compose.yml)、[`deploy/systemd/cloud-torrent.service`](../../deploy/systemd/cloud-torrent.service)、[`deploy/systemd/security-dropin.conf`](../../deploy/systemd/security-dropin.conf) 与 [`deploy/fleet.conf.example`](../../deploy/fleet.conf.example) 模板。如需在 CI 自动产出正式签名的 Android Release APK，请在仓库 Secrets 中配置 `ANDROID_KEYSTORE_BASE64`、`ANDROID_KEY_ALIAS`、`ANDROID_KEY_PASSWORD` 与 `ANDROID_STORE_PASSWORD`。

---

## 2. 网络与防火墙端口矩阵

按默认配置（`--port 3000`、`IncomingPort: 50007`），Cloud Torrent 会监听以下端口：

| 端口与协议 | 配置方式 | 用途 | 公网放行建议 |
| --- | --- | --- | --- |
| **`3000/tcp`** | `--port` / `PORT` | Web 界面、REST API、HTTP `206` 流媒体播放、`/healthz`、`/readyz` | 建议绑定 `127.0.0.1` 由 HTTPS 反代转发（`443/tcp`），或直接启用 TLS |
| **`50007/tcp`** | 设置 -> `IncomingPort` | BitTorrent v1/v2/混合种子入站 Peer 连接 | **建议放行 / 端口映射**，提升入站连接与下载速度 |
| **`50007/udp`** | 设置 -> `IncomingPort` | BitTorrent uTP 与 Mainline DHT 路由 | **建议放行 / 端口映射**，维持 DHT 节点活性 |
| **`50008/tcp`** | 自动绑定（`IncomingPort + 1`） | 纯 Go eD2K 入站 Peer 监听（HighID 连通探测、LowID/Buddy 回调、分块上传） | **建议放行 / 端口映射**，以获取 eD2K **HighID** |
| **`50008/udp`** | 自动绑定（`IncomingPort + 1`） | Kademlia v2 UDP DHT（v6+/v8 加密路由与防火墙探测） | **建议放行 / 端口映射**，使 KAD 进入**开放（非防火墙）**状态 |

> **为何 eD2K TCP 与 KAD UDP 共用 `50008` 端口？** Cloud Torrent 有意将 eD2K TCP 监听与 Kademlia v2 UDP 节点统一绑定在 `IncomingPort + 1`，只需一条 TCP+UDP 防火墙/NAT 规则即可同时达成 eD2K HighID 与 KAD 公网开放状态。

### 部署后验证 P2P 连通性

服务启动 2–3 分钟后，请求 `/api/network/status`（或在 **设置 -> 网络与 P2P 状态** 中查看）：

```sh
curl -fsS -u "admin:your-password" https://media.example.com/api/network/status | jq .p2p
```

健康生产节点的典型指标：
- `btDhtNodesLive > 0`（BitTorrent DHT 正常运行）
- `ed2kHighId: true` 且 `ed2kServersHealthy > 0`（eD2K 服务器可反向连通 `50008/tcp`）
- `kadContacts > 0`、`kadVerified > 0` 且 `kadFirewalled: false`（`50008/udp` 双向通畅）

---

## 3. 安全加固部署模板

### 3.1 加固版 Docker Compose

先创建仅限 root 可读的 `.env` 文件（`chmod 600 .env`），写入 `AUTH=admin:请使用高强度随机密码`，然后使用只读根文件系统、清空 Linux Capabilities 并映射完整 P2P 端口启动：

```yaml
services:
  cloud-torrent:
    image: ghcr.io/vibewatch/cloud-torrent:0.1.86
    container_name: cloud-torrent
    restart: unless-stopped
    user: "10001:10001"
    read_only: true
    security_opt:
      - no-new-privileges:true
    cap_drop:
      - ALL
    tmpfs:
      - /tmp:size=256m,noexec,nosuid
    ports:
      # 前置宿主机 HTTPS 反向代理时仅绑定回环地址
      - "127.0.0.1:3000:3000/tcp"
      # BitTorrent TCP / uTP / DHT
      - "50007:50007/tcp"
      - "50007:50007/udp"
      # eD2K HighID TCP 与 KAD v2 UDP（IncomingPort + 1）
      - "50008:50008/tcp"
      - "50008:50008/udp"
    env_file:
      - .env
    environment:
      TITLE: "Cloud Torrent"
      CONFIG_PATH: "/config/cloud-torrent.json"
      DOWNLOAD_DIRECTORY: "/downloads"
      MEDIA_DIRECTORY: "/media"
      XDG_CACHE_HOME: "/config/.cache"
      # 可选：低内存主机设置 Go 堆内存软上限（见第 8 节）
      # GOMEMLIMIT: "512MiB"
      # 可选：支持热重载的索引源/元数据/字幕出站代理
      # OUTBOUND_PROXY: "socks5h://127.0.0.1:1080"
    volumes:
      - /srv/cloud-torrent/config:/config
      - /srv/cloud-torrent/downloads:/downloads
      - /srv/cloud-torrent/media:/media
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:3000/readyz"]
      interval: 30s
      timeout: 5s
      start_period: 20s
      retries: 3
```

> **锁定镜像版本标签**：生产环境建议固定具体发布标签（如 `ghcr.io/vibewatch/cloud-torrent:0.1.86`），避免直接追踪 `:latest` 或 `:main` 造成非预期变更。

### 3.2 加固版 Linux `systemd` 服务

将凭据写入权限为 `0640`（属主 `root:cloud-torrent`）的 `/etc/cloud-torrent/env`，避免密码暴露在 `ps aux` 或 `systemctl status` 中：

```sh
sudo install -d -m 0750 -o root -g cloud-torrent /etc/cloud-torrent
sudo tee /etc/cloud-torrent/env >/dev/null <<'EOF'
AUTH=admin:请使用高强度随机密码
TITLE=Cloud Torrent
GOMEMLIMIT=512MiB
EOF
sudo chmod 0640 /etc/cloud-torrent/env
sudo chown root:cloud-torrent /etc/cloud-torrent/env
```

`/etc/systemd/system/cloud-torrent.service`：

```ini
[Unit]
Description=Cloud Torrent Multi-Protocol Media Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=cloud-torrent
Group=cloud-torrent
EnvironmentFile=/etc/cloud-torrent/env
ExecStart=/usr/local/bin/cloud-torrent \
  --host 127.0.0.1 \
  --port 3000 \
  --config-path /srv/cloud-torrent/config/cloud-torrent.json \
  --download-directory /srv/cloud-torrent/downloads \
  --media-directory /srv/cloud-torrent/media
Restart=on-failure
RestartSec=5
TimeoutStopSec=30
LimitNOFILE=65536

# 文件系统与权限加固
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
ReadWritePaths=/srv/cloud-torrent/config /srv/cloud-torrent/downloads /srv/cloud-torrent/media

[Install]
WantedBy=multi-user.target
```

> **优雅停机**：收到 `SIGINT`/`SIGTERM` 时，Cloud Torrent 会依次排空活跃 HTTP 连接、停止 FFmpeg 任务、落盘 P2P 优质节点缓存（`bt-dht-nodes.json`、`kad-nodes.json`、`ed2k-servers.json`）与 `state.json`。保留 `TimeoutStopSec=30` 可确保状态完整写入。

---

## 4. 生产 HTTPS 反向代理配置

在任何反向代理前部署 Cloud Torrent 时，务必满足以下三点：

1. **保留原始 `Host` 请求头**：Cloud Torrent 的同源写保护会校验 `Origin`/`Referer` 与 `r.Host` 一致性。
2. **关闭响应缓冲**：确保 HTTP `206 Partial Content` 视频拖拽定位、边下边播与大文件夹 `.zip` 打包流畅无卡顿。
3. **放宽请求体大小（`16 MiB`）与读写超时**：`.torrent` 上传上限为 `8 MiB`，长视频播放与下载连接可持续数小时。

### Nginx

```nginx
server {
    listen 443 ssl http2;
    server_name media.example.com;

    ssl_certificate     /etc/letsencrypt/live/media.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/media.example.com/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;

    client_max_body_size 16M;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
```

### Caddy（自动 HTTPS 证书）

```caddyfile
media.example.com {
    header Strict-Transport-Security "max-age=31536000; includeSubDomains"
    request_body {
        max_size 16MB
    }
    reverse_proxy 127.0.0.1:3000 {
        flush_interval -1
        transport http {
            read_timeout 1h
            write_timeout 1h
        }
    }
}
```

### Traefik（Docker 标签）

```yaml
labels:
  - "traefik.enable=true"
  - "traefik.http.routers.cloud-torrent.rule=Host(`media.example.com`)"
  - "traefik.http.routers.cloud-torrent.entrypoints=websecure"
  - "traefik.http.routers.cloud-torrent.tls.certresolver=letsencrypt"
  - "traefik.http.services.cloud-torrent.loadbalancer.server.port=3000"
  - "traefik.http.services.cloud-torrent.loadbalancer.responseforwarding.flushinterval=-1"
```

---

## 5. 原子化升级与快速回滚

Linux 不允许原地覆盖正在运行的可执行文件（会触发 `ETXTBSY`）。请始终按“备份 -> 下载校验 -> 原子重命名替换 -> 重启 -> 健康校验”的流程操作：

`Fleet deployment` 工作流会对已发布的 Linux amd64 二进制校验 `SHA256SUMS-desktop.txt`，并使用 `production` 环境。请配置环境 secrets `FLEET_INVENTORY`、`FLEET_SSH_KEY` 与 `FLEET_KNOWN_HOSTS`；inventory 中的 SSH 密钥路径应为 `~/.ssh/cloud-torrent-fleet`。可选仓库变量 `FLEET_DEPLOY_ENABLED=true` 会在发布后调度该工作流，也可手动指定 canary 或服务器列表。后续服务器失败时，会按逆序回滚之前已成功的服务器。

### `systemd` 二进制升级步骤

```sh
VERSION="0.1.86"
BIN="/usr/local/bin/cloud-torrent"

# 1. 升级前备份旧二进制与 /config
sudo cp -p "$BIN" "${BIN}.bak"
tar -czf "/var/backups/cloud-torrent-config-$(date +%Y%m%d-%H%M%S).tar.gz" /srv/cloud-torrent/config

# 2. 下载并验证新版本二进制
curl -fL "https://github.com/vibewatch/cloud-torrent/releases/download/v${VERSION}/cloud-torrent_${VERSION}_linux_amd64.tar.gz" -o /tmp/ct.tar.gz
tar -xzf /tmp/ct.tar.gz -C /tmp cloud-torrent
chmod 0755 /tmp/cloud-torrent
/tmp/cloud-torrent --version   # 确认输出版本号与目标版本一致

# 3. 原子替换并重启
sudo install -m 0755 /tmp/cloud-torrent "${BIN}.new"
sudo mv -f "${BIN}.new" "$BIN"
rm -f /tmp/ct.tar.gz /tmp/cloud-torrent
sudo systemctl restart cloud-torrent.service

# 4. 上线后健康校验
curl -fsS http://127.0.0.1:3000/healthz
curl -fsS http://127.0.0.1:3000/readyz
curl -fsS -u "admin:your-password" http://127.0.0.1:3000/api/diagnostics | jq '{version, uptimeSeconds, ready}'
```

### 一键回滚

```sh
sudo mv -f "${BIN}.bak" "$BIN"
sudo systemctl restart cloud-torrent.service
curl -fsS http://127.0.0.1:3000/readyz
```

---

## 6. 备份、恢复与容灾策略

Cloud Torrent 将**权威状态**、**可重建缓存**与**大体积媒体文件**清晰隔离：

| 路径 | 类别 | 是否需备份 | 内容说明 |
| --- | --- | --- | --- |
| `<config>/cloud-torrent.json` | **权威数据** | **是（每日）** | 存储根目录、端口、速率限制、队列与保留策略 |
| `<config>/media-library.json` | **权威数据** | **是（每日）** | 媒体库记录、手动元数据绑定与入库预留事务 |
| `<config>/state/state.json` | **权威数据** | **是（每日）** | BT / eD2K / HTTP 活跃与未完成任务状态 |
| `<config>/state/integrations.json` | **权威敏感数据** | **是（加密备份）** | API 密钥、出站代理、自定义索引源、分时段限速与通知配置 |
| `<config>/state/watchlist.json`、`subscriptions.json`、`watch-history.json` | **权威数据** | **是（每日）** | 追剧关注、RSS/关键词订阅规则、跨设备续播进度 |
| `<config>/state/p2p-identity.json`、`bt-dht-nodes.json`、`kad-nodes.json`、`ed2k-servers.json` | **P2P 预热状态** | 建议备份 | 固定 eD2K/KAD 节点身份与优质引导节点缓存 |
| `<config>/media-catalog.json`、`state/provider-health.json`、`state/tracker-health.json` | **可重建缓存** | 可选 | 启动后可自动从上游刷新 |
| `<config>/media-previews/`、`state/pieces/` | **可重建缓存** | 可选 | 12 帧预览图与 BitTorrent 分片校验数据库（可自动重建） |
| `<cache-root>/cloud-torrent-media/` | **临时缓存** | **否** | 临时 HLS 切片与上限 `512 MiB` 的字幕缓存 |
| `<downloads>/` 与 `<media>/` | **用户媒体文件** | 按存储策略 | 下载暂存区与已整理永久媒体库 |

### 从备份恢复

1. 先停止 `cloud-torrent` 服务，避免后台协程覆盖恢复中的 JSON 文件。
2. 还原 `<config>/` 并确保目录属主（`cloud-torrent:cloud-torrent` 或 `10001:10001`）及敏感文件权限（`chmod 600 <config>/state/integrations.json`）正确。
3. 确认 `cloud-torrent.json` 中指向的 `<downloads>/` 与 `<media>/` 路径存在且可写。
4. 启动服务并验证 `GET /readyz` 返回 HTTP `200`。

---

## 7. 监控、结构化日志与推送告警

### 健康探针、Prometheus 指标与诊断接口

| 接口 | 认证要求 | 推荐用途 |
| --- | --- | --- |
| `GET` / `HEAD /healthz` | 免认证 | 负载均衡 / Kubernetes `livenessProbe`（返回 `200 {"status":"ok"}`） |
| `GET` / `HEAD /readyz` | 免认证 | 容器 `HEALTHCHECK` / `readinessProbe`（校验引擎运行态及 6 个配置/存储目录可写；失败返回 `503`，结果缓存 `15s`） |
| `GET` / `HEAD /metrics` | Basic Auth | 零依赖 Prometheus `0.0.4` 指标端点（按路由请求量与耗时直方图、慢请求与 Panic、种子状态/速率/磁盘/媒体库/播放任务 Gauge、Go 堆内存/协程及前端 RUM 计数） |
| `GET /api/health` | Basic Auth | 详细存储目录健康检查与低磁盘空间状态 |
| `GET /api/diagnostics` | Basic Auth | 零敏感信息 JSON 诊断快照（版本、运行时长、堆内存/GC、请求/错误/慢请求计数、主要接口 `p50/p95/p99` 耗时、目录新鲜度、媒体库/预览/HLS 计数及前端遥测汇总） |
| `POST /api/telemetry` | Basic Auth | 限流保护（单 IP `60` 批/分钟，上限 `16 KiB` / `32` 条）的无 PII 前端埋点与异常上报入口（`page_view`、`action`、`vital`、`playback`、`api_error`、`api_slow`、`js_error`、`promise_error`） |
| `GET /api/telemetry/summary` | Basic Auth | 聚合前端 Web Vitals（`TTFB`/`DCL`/`FCP`/`LCP`/`TTFF` 的 `p50`/`p95`）、去重后的近期前端错误及高频接口延迟，用于驱动**设置 -> 诊断**实时观测面板 |
| `GET /api/network/status` | Basic Auth | 实时 BitTorrent DHT、eD2K HighID 与服务器健康数、KAD v2 防火墙状态、当前分时段限速与 Tracker/索引源健康统计 |

### 统一结构化日志、日志级别与请求追踪

- **统一 `slog` 日志流**：所有 HTTP、后台任务与 Go 标准库 `log.Printf` 输出均桥接至同一条 `stderr` 结构化日志流，固定附带 `service="cloud-torrent"` 与 `version`。
- **级别与格式参数**：支持 `--log-level` / `LOG_LEVEL`（`debug`、`info`、`warn`、`error`，默认 `info`）、`--log-format` / `LOG_FORMAT`（`json` 或 `text`，默认 `json`）以及 `--log`（同时记录 `2xx`/`3xx` 成功请求）。
- **链路追踪与慢请求告警**：所有响应携带 `X-Request-ID` 与 W3C `traceparent`。核心结构化事件包括 `server_started`、`server_shutdown_complete`、`http_request`、`http_panic`、`slow_http_request`（非流式请求 `>= 2000ms` 自动触发 `WARN`）、`operation_started`/`operation_finished` 与 `client_error`。
- **安全响应头**：全局下发 `X-Content-Type-Options: nosniff`、`Referrer-Policy: same-origin`、`X-Frame-Options: DENY`、`Permissions-Policy` 与严格 `Content-Security-Policy`；在原生 TLS 或 `X-Forwarded-Proto: https` 代理下自动附加 `Strict-Transport-Security`（`max-age=31536000; includeSubDomains`）。
- `systemd` 环境下可通过 `journalctl -u cloud-torrent.service -f` 实时查看纯 JSON 日志。

### Prometheus 采集配置与推荐告警规则

```yaml
scrape_configs:
  - job_name: cloud-torrent
    scrape_interval: 15s
    metrics_path: /metrics
    static_configs:
      - targets: ['127.0.0.1:3000']
    # basic_auth: { username: admin, password: <secret> }
```

推荐告警表达式：
1. **服务 Panic（严重）**：`increase(cloud_torrent_http_panics_total[5m]) > 0`
2. **5xx 错误突增（严重）**：`sum(rate(cloud_torrent_http_requests_total{status_class="5xx"}[5m])) / clamp_min(sum(rate(cloud_torrent_http_requests_total[5m])), 1) > 0.05`
3. **核心接口 p95 延迟退化（告警）**：`histogram_quantile(0.95, sum by (le, route) (rate(cloud_torrent_http_request_duration_seconds_bucket{route=~"/api/(state|library|search|movies|media-library)"}[5m]))) > 2`
4. **磁盘可用空间不足（告警）**：`cloud_torrent_disk_free_bytes / clamp_min(cloud_torrent_disk_total_bytes, 1) < 0.10`
5. **前端报错激增（告警）**：`increase(cloud_torrent_client_errors_total[10m]) > 10`
6. **协程泄漏预警（告警）**：`cloud_torrent_go_goroutines > 2000` 持续 `10m`

### 隐私优先的前端埋点与异常监控（RUM）

浏览器端（`web/src/telemetry.ts`）每 `15s` 批量上报（或在 `visibilitychange` / `pagehide` 通过 `sendBeacon` 静默冲刷）至 `POST /api/telemetry`。系统绝不采集文件名、片名、搜索词、磁力/eD2K 链接、查询参数、服务器路径与凭据，并在服务端执行二次脱敏。

### 多渠道推送通知与 Webhook HMAC 验签

在 **设置 -> 集成与通知** 中可按事件开启推送：`download_complete`（下载完成）、`import_complete`（入库完成）、`watchlist_match`（追剧命中）、`subscription_match`（订阅命中）以及 `low_disk`（低磁盘阈值，单位 GB，6 小时去重冷却）：

- **支持渠道**：自定义 HTTP(S) Webhook、Telegram Bot、Bark、飞书、企业微信。
- **Webhook 签名校验**：配置 `webhookSecret` 后，请求头会附带 `X-CloudTorrent-Signature: sha256=<hex>`（算法为 `HMAC-SHA256(secret, rawRequestBody)`），接收端请使用常量时间比较验证签名。
- **连通性测试**：点击**测试通知**（`POST /api/integrations/notifications/test`）可即时验证所有已启用渠道；传输错误已做自动脱敏，绝不在日志或响应中泄露 Bot Token 或 Webhook 密钥。

---

## 8. 容量规划与硬件转码配置

### 低内存 VPS 调优（`GOMEMLIMIT`）

建议将 `GOMEMLIMIT` 设为可用内存的 60%–70%，为操作系统页缓存与可选 `ffmpeg` 子进程保留余量：

| 主机 / 容器内存 | 推荐 `GOMEMLIMIT` | 自动激活的引擎档位 |
| --- | --- | --- |
| `512 MiB` | `256MiB` | 极省内存档：单种子上限 16 连接、4 半开连接、100 Peer 水位、`8 MiB` 未校验缓冲、1 线程校验 |
| `1 GiB` | `512MiB` | 均衡低内存档：单种子上限 32 连接、8 半开连接、200 Peer 水位、`32 MiB` 未校验缓冲、1 线程校验 |
| `2 GiB+` | *（留空或 `1GiB`+）* | 标准高吞吐档位 |

### 硬件视频加速（兼容转码兜底场景）

Cloud Torrent 默认优先 **原画直连（Direct Play）** 与 **无损 `-c:v copy` fMP4 HLS**（零视频重编码）。当移动设备或不支持的浏览器需要 H.264/AAC 兜底转码时，可在 Docker Compose 中直通宿主机 GPU：

- **Intel QSV / AMD VAAPI（Linux）：**
  ```yaml
  devices:
    - /dev/dri:/dev/dri
  group_add:
    - "render" # 或宿主机 /dev/dri/renderD128 的数字 GID
  ```
- **NVIDIA NVENC**：安装 NVIDIA Container Toolkit 后添加 `gpus: all` 并配置 `NVIDIA_DRIVER_CAPABILITIES=compute,video,utility`。
- 在 **设置 -> 播放与自动化** 中选择 `Auto`、`NVENC`、`QSV` 或 `VAAPI`，并可通过 `GET /api/integrations` 中的 `hardwareEncoder` 字段确认检测结果。
