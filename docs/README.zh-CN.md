# Cloud Torrent 文档中心

**[English](README.md)** · **[项目首页](../README.zh-CN.md)** · **[安全策略](../SECURITY.md)** · **[更新日志](../CHANGELOG.md)** · **[参与贡献](../CONTRIBUTING.zh-CN.md)**

欢迎来到 Cloud Torrent 文档中心。所有用户手册、运维手册、设计规范、架构文档、接口参考与开发者指南均完整提供 **简体中文** 与 **English** 双语版本。

---

## 推荐阅读路线

```mermaid
flowchart TB
    Start["从这里开始"] --> User["终端用户与运维部署者"]
    Start --> Dev["开发者与贡献者"]

    User --> U1["1. 快速开始与部署"]
    U1 --> U2["2. 发现、搜索与下载管理"]
    U2 --> U3["3. 媒体库与规范化入库"]
    U3 --> U4["4. 浏览器影院播放器与字幕"]
    U4 --> U5["5. 设置、P2P/代理与排障"]
    U5 --> U6["6. 生产部署、加固与运维手册"]

    Dev --> D1["1. 开发环境与工程不变量"]
    D1 --> D2["2. 系统架构总览"]
    D2 --> D3["3. 产品 UX 与设计系统"]
    D3 --> D4["4. HTTP API 与流媒体接口"]
    D4 --> D5["5. 测试金字塔与 CI"]
```

---

## 用户与运维指南（`docs/guide/`）

| 主题 | 简体中文 | English | 内容简介 |
| --- | --- | --- | --- |
| **入门与部署** | [getting-started.zh-CN.md](guide/getting-started.zh-CN.md) | [getting-started.md](guide/getting-started.md) | Docker、二进制安装、CLI 参数、环境变量、三目录隔离、HTTPS/反代与 systemd 配置。 |
| **发现、搜索与下载** | [discovery-and-downloads.zh-CN.md](guide/discovery-and-downloads.zh-CN.md) | [discovery-and-downloads.md](guide/discovery-and-downloads.md) | 影视发现墙、追剧关注自动洗版、RSS/搜索订阅、33+ 聚合资源搜索、Magnet/eD2K/KAD/HTTP 添加与统一“下载”工作区。 |
| **媒体库与入库** | [media-library-and-import.zh-CN.md](guide/media-library-and-import.zh-CN.md) | [media-library-and-import.md](guide/media-library-and-import.md) | 12 帧画质预览、元数据匹配、只读预览与确认令牌入库、集成“继续观看”筛选、规范命名与硬链接存储。 |
| **影院播放器** | [cinema-player.zh-CN.md](guide/cinema-player.zh-CN.md) | [cinema-player.md](guide/cinema-player.md) | 直连 / 虚拟文件头多音轨 / 无损 fMP4 HLS、WebGPU 画质增强、Web Audio 音效、射手/ASSRT/OpenSubtitles 字幕与快捷键。 |
| **设置与排障** | [settings-and-troubleshooting.zh-CN.md](guide/settings-and-troubleshooting.zh-CN.md) | [settings-and-troubleshooting.md](guide/settings-and-troubleshooting.md) | 存储与分时段限速、P2P 状态、出站代理、多渠道推送通知、可选 API 密钥、自定义索引源、低内存调优与 FAQ。 |
| **生产运维与加固** | [production-operations.zh-CN.md](guide/production-operations.zh-CN.md) | [production-operations.md](guide/production-operations.md) | 上线清单、防火墙端口矩阵（`50007`/`50008`）、加固版 Compose/systemd、Nginx/Caddy/Traefik、原子升级回滚、Prometheus `/metrics`、统一 `slog` 日志、前端 RUM 埋点、备份容灾与 GPU 转码。 |
| **移动端应用（Android & iOS）** | [mobile/README.md](../mobile/README.md) | [mobile/README.md](../mobile/README.md) | Flutter 原生客户端（`media_kit`/`libmpv` 硬解影院播放、扫码配对、内外网自动切换、离线缓存与双端 CI 构建）。 |

---

## 产品与设计（`docs/design/`）

| 主题 | 简体中文 | English | 内容简介 |
| --- | --- | --- | --- |
| **UX 与设计系统** | [design-system.zh-CN.md](design/design-system.zh-CN.md) | [design-system.md](design/design-system.md) | 产品理念、导航信息架构、字体/色彩/间距令牌、静默降级原则、无障碍与双语术语契约。 |

---

## 系统架构（`docs/architecture/`）

| 主题 | 简体中文 | English | 内容简介 |
| --- | --- | --- | --- |
| **系统架构总览** | [overview.zh-CN.md](architecture/overview.zh-CN.md) | [overview.md](architecture/overview.md) | 单二进制拓扑、BT/eD2K/HTTP 引擎、并发隔离、存储布局、三级媒体管线与安全边界。 |
| **HTTP API 参考** | [api.zh-CN.md](architecture/api.zh-CN.md) | [api.md](architecture/api.md) | 完整 REST 接口、任务变更、分页文件树、媒体库与入库契约、流式播放与健康探针。 |

---

## 开发者指南（`docs/development/`）

| 主题 | 简体中文 | English | 内容简介 |
| --- | --- | --- | --- |
| **开发与工程约束** | [setup.zh-CN.md](development/setup.zh-CN.md) | [setup.md](development/setup.md) | 仓库目录结构、Go + Vite 本地联调、领域边界表、持久化/锁不变量与版本发版策略。 |
| **测试与质量保障** | [testing.zh-CN.md](development/testing.zh-CN.md) | [testing.md](development/testing.md) | Go 单元/竞态/模糊/基准测试、Node 单测、Playwright E2E、真实媒体集成测试与 CI。 |

---

## 界面截图清单（`docs/images/`）

| 文件名 | 说明 |
| --- | --- |
| `movies-discovery.png` | 影视发现海报墙（桌面端） |
| `movie-detail.png` | 影片详情弹窗、追剧自动洗版与多版本选择 |
| `search-torrents.png` | 多协议聚合资源搜索与频道预设 |
| `files-downloads.png` | 统一“下载”任务进度与目录树 |
| `media-library.png` | 媒体库画廊与“继续观看”栏 |
| `cinema-player.png` | 浏览器影院播放器（透明双语字幕） |
| `settings.png` | 存储、API 密钥、索引源与播放设置 |
| `mobile-view.png` | 移动端响应式海报墙与底部导航栏 |
