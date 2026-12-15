# 入门与部署指南

**[English](getting-started.md)** · **[文档中心](../README.zh-CN.md)** · **[下一篇：发现、搜索与下载 ->](discovery-and-downloads.zh-CN.md)**

本指南介绍如何通过 Docker、预编译二进制或源码部署 Cloud Torrent，配置三目录隔离存储，并通过 HTTPS 安全地进行远程访问。

---

## 1. Docker 快速部署（推荐）

官方镜像默认以非 root 用户（`10001:10001`）运行，并内置 `ffmpeg`、`ffprobe`、`libass` 与字体，开箱即支持完整播放、多音轨切换与字幕渲染。

```sh
docker run -d --name cloud-torrent \
  --restart unless-stopped \
  -p 3000:3000 \
  -p 50007:50007/tcp \
  -p 50007:50007/udp \
  -p 50008:50008/tcp \
  -p 50008:50008/udp \
  -e AUTH="admin:请替换为强密码" \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/vibewatch/cloud-torrent:latest
```

> **P2P 端口说明**：`50007/tcp+udp` 用于 BitTorrent（`IncomingPort`）；`50008/tcp+udp`（`IncomingPort + 1`）统一用于 eD2K TCP 监听（HighID 与回调）与 Kademlia v2 UDP DHT 节点。生产环境加固部署（只读根文件系统、`EnvironmentFile`、Caddy/Traefik、原子升级与备份）详见 [生产运维手册](production-operations.zh-CN.md)。

### Docker Compose 示例

```yaml
services:
  cloud-torrent:
    image: ghcr.io/vibewatch/cloud-torrent:latest
    container_name: cloud-torrent
    restart: unless-stopped
    ports:
      - "3000:3000"
      - "50007:50007/tcp"
      - "50007:50007/udp"
      - "50008:50008/tcp"
      - "50008:50008/udp"
    environment:
      TITLE: "Cloud Torrent"
      AUTH: "admin:请替换为强密码"
      DOWNLOAD_DIRECTORY: "/downloads"
      MEDIA_DIRECTORY: "/media"
      # 可选：小内存 VPS 上设置 Go 堆内存软上限
      # GOMEMLIMIT: "256MiB"
      # 可选：索引源、元数据与字幕出站代理
      # OUTBOUND_PROXY: "socks5h://127.0.0.1:1080"
    volumes:
      - ./config:/config
      - ./downloads:/downloads
      - ./media:/media
```

启动后在 Chrome、Edge、Safari 或 Firefox 中打开 **`http://<服务器地址>:3000`**。

---

## 2. 独立二进制与源码构建

### 预编译二进制

从 GitHub Releases 下载对应平台（**Linux / macOS / Windows**）的压缩包后直接运行：

```sh
./cloud-torrent \
  --host 127.0.0.1 \
  --port 3000 \
  --auth "admin:请替换为强密码" \
  --config-path /srv/cloud-torrent/config/cloud-torrent.json \
  --download-directory /srv/cloud-torrent/downloads \
  --media-directory /srv/cloud-torrent/media
```

> **建议安装 FFmpeg**：在服务器的 `PATH` 中安装 `ffmpeg` 与 `ffprobe` 后，即可解锁容器探测、零拷贝/HLS 多音轨切换、内嵌字幕提取、12 帧画质预览与兼容转码。未安装时仍可直接原画播放浏览器原生支持的格式。

### 从源码编译

需要 `go.mod` 中声明的 Go 版本及 Node.js LTS：

```sh
npm ci
npm run build
go build -o cloud-torrent ./cmd/cloud-torrent
./cloud-torrent --host 127.0.0.1
```

---

## 3. 三目录隔离存储架构

Cloud Torrent 强制要求**配置、下载暂存与媒体库**分别位于三个互不重叠的绝对路径目录（解析符号链接后仍不可重叠）：

```mermaid
flowchart LR
    CFG["/config\n设置、发现缓存、媒体库索引、\n任务状态与分片校验库"]
    DL["/downloads\n活跃下载、暂存目录\n与 .cloud-torrent/deleting"]
    MED["/media\n规范化电影、剧集\n与音乐媒体库"]
    DL -->|"确认入库\n(同磁盘卷秒级硬链接)"| MED
```

- **配置目录（`--config-path`）**：默认 `config/cloud-torrent.json`。备份此目录即可保留所有设置、追剧列表、媒体库元数据与观看进度。
- **下载目录（`--download-directory`）**：默认同级 `downloads/`，用于存放活跃下载与待整理文件。
- **媒体库目录（`--media-directory`）**：默认同级 `media/`，也可在**设置 -> 存储与下载**中添加多个命名媒体库位置（如 `Cinema NAS`、`4K Archive`）。

> 在设置中修改存储路径时，程序绝不会擅自搬移磁盘上已有文件。

---

## 4. 命令行参数与环境变量

| 参数 | 短参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `--title` | `-t` | `TITLE` | `Cloud Torrent` | 网页标题与顶栏实例名称 |
| `--port` | `-p` | `PORT` | `3000` | HTTP/HTTPS 监听端口 |
| `--host` | `-h` | — | 所有网卡 | 监听地址（配合本地反代建议设为 `127.0.0.1`） |
| `--auth` | `-a` | `AUTH` | *(无)* | HTTP 基础认证凭据（`用户名:密码`） |
| `--config-path` | `-c` | `CONFIG_PATH` | `config/cloud-torrent.json` | 配置文件路径 |
| `--download-directory` | — | `DOWNLOAD_DIRECTORY` | 同级 `downloads/` | 初始下载目录（已保存配置优先） |
| `--media-directory` | — | `MEDIA_DIRECTORY` | 同级 `media/` | 初始媒体库目录（已保存配置优先） |
| `--catalog-path` | — | — | 配置目录内 | 本地影视发现目录缓存文件路径 |
| `--cert-path` | `-r` | — | *(无)* | 直接启用 TLS 的证书路径 |
| `--key-path` | `-k` | — | *(无)* | 直接启用 TLS 的私钥路径 |
| `--log` | `-l` | — | `false` | 记录成功请求的结构化日志（错误与慢请求始终记录） |
| `--log-level` | — | `LOG_LEVEL` | `info` | 结构化日志最低输出级别（`debug`、`info`、`warn`、`error`） |
| `--log-format` | — | `LOG_FORMAT` | `json` | 统一 `slog` 标准错误输出格式（`json` 或 `text`） |
| `--open` | `-o` | — | `false` | 启动后自动使用默认浏览器打开界面 |
| `--version` | `-v` | — | — | 输出版本号后退出 |

### 可选环境变量

| 变量名 | 用途 |
| --- | --- |
| `XDG_CACHE_HOME` | 临时 HLS 分片与 `512 MiB` 上限字幕缓存的根目录（默认 `<配置目录>/.cache`）。 |
| `GOMEMLIMIT` | Go 堆内存软上限（如 `256MiB`），低内存环境下自动降低 BT 连接数与分片校验并发。 |
| `OUTBOUND_PROXY` | 可选的出站代理（`http://`、`https://`、`socks5://`、`socks5h://`），用于索引源、元数据与字幕抓取（亦可在**设置**中热重载）。 |
| `TMDB_API_KEY`、`OMDB_API_KEY`、`OPENSUBTITLES_API_KEY`、`OPENSUBTITLES_USER_AGENT`、`ASSRT_API_TOKEN` | 可选的外部服务密钥（也可直接在**设置 -> API 密钥与元数据**页面填写并测试）。 |

---

## 5. 安全远程访问（HTTPS 与反向代理）

**切勿将未设置密码的实例直接暴露到公网。** Cloud Torrent 面向个人或可信家庭环境设计，不支持多租户隔离。

### 直接启用 TLS

```sh
./cloud-torrent --auth "user:强密码" \
  --cert-path /etc/letsencrypt/live/media.example.com/fullchain.pem \
  --key-path /etc/letsencrypt/live/media.example.com/privkey.pem
```

### Nginx 反向代理配置

务必透传原始 `Host` 请求头（用于同源写保护校验），关闭代理缓冲以保障拖动进度条顺滑，并拉长超时时间以支持长视频流与文件夹打包下载：

```nginx
server {
    listen 443 ssl http2;
    server_name media.example.com;

    client_max_body_size 16M;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 3600s;
    }
}
```

### Linux `systemd` 服务示例

建议将 `AUTH=admin:change-me` 写入权限 `0640` 的 `EnvironmentFile=/etc/cloud-torrent/env`，避免明文密码出现在进程命令行中（完整安全沙箱模板见 [生产运维手册](production-operations.zh-CN.md)）：

```ini
[Unit]
Description=Cloud Torrent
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

[Install]
WantedBy=multi-user.target
```

---

## 6. 界面导航概览（桌面端与移动端）

界面围绕四个核心工作台组织，在移动端自动折叠为底部固定导航栏：

| 桌面端标签 | 移动端标签 | 英文界面 | 用途 |
| --- | --- | --- | --- |
| **影视发现** | **发现** | **Movies & TV** | 新片与近期剧集海报墙、**追剧关注**自动洗版 |
| **资源搜索** | **搜索** | **Resource search** | 33+ BT 站点、`eD2K 服务器` 与 `KAD 网络` 多协议聚合检索 |
| **下载** | **下载** | **Downloads** | 统一的下载任务管理、服务器目录树与入库暂存 |
| **媒体库** | **媒体库** | **Media library** | 已整理入库的电影、剧集、音乐与集成式“继续观看”筛选 |

![移动端界面](../images/mobile-view.png)
