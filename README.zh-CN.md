# Cloud Torrent（中文）

> **[English](README.md)** · **[文档导航](docs/README.zh-CN.md)** · **[快速开始](docs/guide/getting-started.zh-CN.md)** · **[生产运维手册](docs/guide/production-operations.zh-CN.md)** · **[安全策略](SECURITY.md)** · **[更新日志](CHANGELOG.md)** · **[参与贡献](CONTRIBUTING.zh-CN.md)**

**Cloud Torrent** 是一款**单二进制、自托管**的多协议媒体下载与浏览器影院系统，使用 Go 与 React 19 构建。它将 **BitTorrent（v1/v2/混合）**、**纯 Go eD2K/eMule 与 Kademlia v2 客户端/服务端**、**断点续传 HTTP/HTTPS 下载**、**新片与剧集发现墙**、**33+ 聚合资源搜索**、**规范化媒体库入库**以及**客户端优先 4K HDR 影院播放器**整合到一个零外部依赖的可执行文件中。

![影视发现墙](docs/images/movies-discovery.png)

## 界面一览

<table>
  <tr>
    <td><img src="docs/images/files-downloads.png" alt="下载" /><br/><sub><b>下载</b> — 统一任务进度与服务器文件树</sub></td>
    <td><img src="docs/images/media-library.png" alt="媒体库" /><br/><sub><b>媒体库</b> — 电影、剧集、音乐与继续观看</sub></td>
  </tr>
  <tr>
    <td><img src="docs/images/cinema-player.png" alt="浏览器影院播放器" /><br/><sub><b>影院播放器</b> — 浏览器内双语字幕、多音轨与画质调节</sub></td>
    <td><img src="docs/images/movie-detail.png" alt="影片详情与追剧关注" /><br/><sub><b>影片详情</b> — 多源清晰度版本、演职员与自动洗版追更</sub></td>
  </tr>
</table>

## 核心特性

- **多协议统一引擎与实时网络诊断**：原生支持 BitTorrent v1/v2/混合种子、纯 Go eD2K/eMule 与 Kademlia v2（RC4 TCP 与加密 KAD v6+/v8 UDP 协议混淆、HighID/Buddy 回调、`>4 GiB` 64 位分块、`server.met`、`nodes.dat` v2 与 180 KiB 块级断点续传）及分片 HTTP(S) 下载，并内置 P2P 网络状态面板与分时段限速计划。
- **影视发现、自动追更与 RSS/搜索订阅**：自动追踪当年新上映电影与近期剧集，提供片源画质评分（4K/HDR/DV/中文字幕/CAM 标识）、TMDB/TVmaze/Wikidata 双语元数据、自动洗版升级，以及定时拉取 RSS/Atom 与关键词订阅自动下载。
- **多协议聚合资源搜索与出站代理**：同时覆盖 33+ 内置 BitTorrent 站点、`eD2K 服务器` 与 `KAD 网络` 实时搜索，支持原地非破坏性协议切换（全部网络 / BT 种子 / eD2K/KAD）、体积筛选、一键复制链接、一键订阅当前搜索（支持规则在线编辑）、自定义 HTML 抓取规则、私有站 Passkey RSS、Torznab 以及热重载 HTTP/HTTPS/SOCKS5 出站代理，无需 Jackett。
- **统一任务与下载工作区 + 消息推送**：将活跃下载、做种任务与服务器下载目录融合在同一棵零闪烁目录树中，支持先选文件、边下边播、基于预览令牌的规范化**整理并入库**（可选开启自动入库），以及 Webhook（HMAC-SHA256）、Telegram、Bark、飞书、企业微信多渠道推送通知。
- **客户端优先浏览器影院与媒体库体验**：优先 HTTP `206` 直连播放、零拷贝 MKV/MP4 虚拟多音轨切换（`?audio=N`）与无损 fMP4 HLS 封装；内置 WebGPU/WebGL2 画质增强、Web Audio 音效、跳过片头、原生 AirPlay、SRT/ASS/WebAssembly 蓝光 PGS 与双语字幕（支持射手 SVPlayer、伪射手 ASSRT 与 OpenSubtitles 智能简体双语选轨，并一键永久保存 UTF-8 字幕到影片同目录），以及集成式“继续观看”筛选、卡片观看进度条、收藏标识、剧集续播下一未看集与多维筛选。
- **生产级安全防线与单二进制封装**：恒定时间 SHA-256 基础认证、同源 CSRF 防护、严格 CSP、贯穿直连与出站代理/重定向的 `internal/netpolicy` SSRF 防护、自定义索引源同源凭据绑定、通知/索引源错误日志脱敏、非 root 容器（`10001:10001`）与原生英/简体中文双语体验。

## 系统工作流概览

```mermaid
flowchart LR
    Discover["1. 影视发现 & 追剧关注"] -->|"选择版本 / 自动洗版"| Workspace["3. 下载\n(任务 + 暂存目录)"]
    Search["2. 资源搜索\n(BT / eD2K / KAD / HTTP)"] -->|"添加链接 / 选择文件"| Workspace
    Workspace -->|"预览命名 -> 确认入库\n(或自动入库)"| Library["4. 媒体库\n(电影 / 剧集 / 音乐)"]
    Workspace -.->|"直连 / 边下边播"| Player["影院播放器\n(WebGPU · Web Audio · PGS/双语字幕)"]
    Library -->|"继续观看 / 剧集连播"| Player
```

## 快速开始

### Docker（推荐，内置 FFmpeg 与字体）

```sh
docker run -d --name cloud-torrent \
  --restart unless-stopped \
  -p 3000:3000 \
  -p 50007:50007/tcp -p 50007:50007/udp \
  -p 50008:50008/tcp -p 50008:50008/udp \
  -e AUTH="admin:change-me" \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/vibewatch/cloud-torrent:latest
```

> `50007/tcp+udp` 用于 BitTorrent（`IncomingPort`）；`50008/tcp+udp`（`IncomingPort + 1`）用于 eD2K HighID TCP 与 Kademlia v2 UDP。生产环境加固配置（只读容器、`systemd`、Nginx/Caddy/Traefik、原子升级与备份）详见 [生产运维手册](docs/guide/production-operations.zh-CN.md)。

在浏览器打开 **`http://localhost:3000`** 即可使用。

### 从源码构建运行

需要 Go（版本见 `go.mod`）与 Node.js LTS：

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1 --port 3000
```

> **安全提示**：切勿将未开启认证的实例暴露到公网。公网访问请始终启用 `--auth`（或 `AUTH` 环境变量）并搭配 TLS 或 HTTPS 反向代理，详见 [SECURITY.md](SECURITY.md)。

## 文档目录

| 分类 | 中文文档 | English | 内容简介 |
| --- | --- | --- | --- |
| **文档总览** | [docs/README.zh-CN.md](docs/README.zh-CN.md) | [docs/README.md](docs/README.md) | 按用户、运维与开发者角色划分的完整阅读路线 |
| **快速开始与部署** | [入门与部署](docs/guide/getting-started.zh-CN.md) | [Getting Started](docs/guide/getting-started.md) | Docker、二进制、CLI 参数、环境变量、反向代理、systemd |
| **生产运维与加固** | [生产运维手册](docs/guide/production-operations.zh-CN.md) | [Production Operations](docs/guide/production-operations.md) | 防火墙端口矩阵、加固版 Compose/systemd、反代、原子升级回滚、备份容灾与 GPU 调优 |
| **安全与版本日志** | [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) | [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) | 威胁模型、SSRF/代理/凭据安全防线、漏洞上报与版本变更记录 |
| **发现、搜索与下载** | [发现、搜索与下载](docs/guide/discovery-and-downloads.zh-CN.md) | [Discovery & Downloads](docs/guide/discovery-and-downloads.md) | 影视发现、追剧关注、RSS/关键词订阅、资源搜索、BT/eD2K/KAD/HTTP 任务管理 |
| **媒体库与规范入库** | [媒体库与入库](docs/guide/media-library-and-import.zh-CN.md) | [Media Library & Import](docs/guide/media-library-and-import.md) | 12 帧预览、元数据匹配、预览令牌入库、命名规则 |
| **浏览器影院播放器** | [影院播放器指南](docs/guide/cinema-player.zh-CN.md) | [Cinema Player](docs/guide/cinema-player.md) | 三级播放管线、画质/音效、文字/PGS 字幕、射手/ASSRT/OpenSubtitles 与快捷键 |
| **设置与排障** | [设置与常见问题](docs/guide/settings-and-troubleshooting.zh-CN.md) | [Settings & Troubleshooting](docs/guide/settings-and-troubleshooting.md) | 存储路径、P2P 网络状态、出站代理、消息推送、分时段限速、低内存、诊断与 FAQ |
| **产品与交互设计** | [设计规范与系统](docs/design/design-system.zh-CN.md) | [Design System](docs/design/design-system.md) | 信息架构、视觉令牌、静默降级与 7 条交互最佳实践、双语术语表 |
| **技术架构** | [系统架构总览](docs/architecture/overview.zh-CN.md) | [Architecture Overview](docs/architecture/overview.md) | 包结构、BT/eD2K/KAD/HTTP 引擎、存储与安全边界、播放与并发模型 |
| **接口参考** | [HTTP API 参考](docs/architecture/api.zh-CN.md) | [HTTP API Reference](docs/architecture/api.md) | 完整 REST、网络状态/订阅/通知、流式播放、字幕保存与健康探针契约 |
| **开发者指南** | [开发与构建指南](docs/development/setup.zh-CN.md) | [Developer Setup](docs/development/setup.md) | 源码结构、本地联调、核心工程不变量与发版流程 |
| **移动端 (Android & iOS)** | [mobile/README.md](mobile/README.md) | [mobile/README.md](mobile/README.md) | Flutter + `media_kit` (`libmpv`) 原生硬解影院客户端、多服务器安全存储与双端 CI 打包 |
| **测试体系** | [测试与质量保障](docs/development/testing.zh-CN.md) | [Testing Guide](docs/development/testing.md) | Go 竞态/模糊/基准测试、前端单测、Playwright E2E 与真实媒体集成测试 |

## 许可证

MIT 许可证，详见 [LICENSE](LICENSE)。BitTorrent 底层引擎致谢 [anacrolix/torrent](https://github.com/anacrolix/torrent)。
