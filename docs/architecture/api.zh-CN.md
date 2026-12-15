# HTTP API 与流媒体接口参考

**[English](api.md)** · **[<- 系统架构总览](overview.zh-CN.md)** · **[开发与工程约束 ->](../development/setup.zh-CN.md)**

所有 `/api/*` 接口均返回 `Cache-Control: no-store`，附带 `X-Request-ID` 与 W3C `traceparent` 追踪头；启用 `--auth` 时强制 HTTP 基础认证，并对非 `GET`/`HEAD` 请求执行同源校验。错误响应统一返回纯文本消息。

---

## 1. 健康探针与诊断

| 方法与路径 | 认证 | 说明 |
| --- | --- | --- |
| `GET` / `HEAD /healthz` | 免认证 | HTTP 存活探针。 |
| `GET` / `HEAD /readyz` | 免认证 | 校验传输引擎运行中且配置、下载、状态、发现目录、媒体库与预览目录均可读写（失败返回 `503`，缓存 15 秒）。 |
| `GET` / `HEAD /metrics` | 需认证 | Prometheus `0.0.4` 标准文本指标端点（按路由 RED 请求量与耗时直方图、慢请求/Panic、种子/速率/磁盘/媒体库/播放任务 Gauge、Go 运行时与前端埋点计数）。 |
| `GET /api/health` | 需认证 | 详细存储检查与低磁盘空间告警。 |
| `GET` / `HEAD /api/diagnostics` | 需认证 | 导出脱敏 JSON 健康诊断报告（版本、运行时间、内存、请求/慢请求与主要路由 `p50/p95/p99` 延迟、目录新鲜度、媒体/预览/转码任务数与前端遥测汇总；不含路径、片名与密钥）。 |
| `POST /api/telemetry` | 需认证 | 带限流的无 PII 前端 RUM 与错误批量上报（`202 Accepted`；上限 `16 KiB` / `32` 条，白名单校验并自动脱敏 URL 与路径）。 |
| `GET` / `HEAD /api/telemetry/summary` | 需认证 | 返回聚合后的前端 Web Vitals（`TTFB`/`DCL`/`FCP`/`LCP`/`TTFF` 分位）、去重近期错误与主要接口延迟。 |
| `GET /api/network/status` | 需认证 | 实时 P2P 快照（`p2p`：BT DHT、eD2K TCP 端口/HighID/服务器数、KAD v2 UDP 端口/节点数/防火墙状态）、当前生效的 `rateLimit` 限速计划与健康 Tracker/站点计数。 |
| `POST /api/network/refresh` | 需认证 | 非阻塞触发 P2P DHT / KAD / eD2K 节点与服务器刷新，返回 `{ started, network }`。 |
| `POST /api/media/diagnostic` | 需认证 | 上报浏览器端播放管线遥测事件（`204 No Content`，服务端记录 `[playback-client]` 日志）。 |

---

## 2. 状态快照、配置与任务操作

| 方法与路径 | 参数 / 请求体 | 说明 |
| --- | --- | --- |
| `GET /api/state` | — | 轮询快照：`{ Config, Storage: { ConfigDirectory }, Torrents, Stats, Media, Health, P2P, RateLimit }`。`Torrents` 仅包含轻量摘要（含 `RootPath` 与 `FileCount`，不含全量文件列表）。 |
| `GET /api/torrent/files` | `?hash=<id>` | 按需拉取展开任务或待选文件任务的详细文件列表（`TorrentFile[]`）。 |
| `POST /api/configure` | `engine.Config` JSON | 校验并持久化系统配置与存储目录（拒绝未知字段及重叠根目录）。 |
| `POST /api/url` | 纯文本 URL（`?review=0\|1`） | 自动识别 `.torrent` 链接或 HTTP(S) 直链（返回头 `X-Transfer-Protocol: bittorrent\|http`）。 |
| `POST /api/magnet` | 磁力链接文本（`?review=0\|1`） | 添加单条或多行 BitTorrent 磁力链接。 |
| `POST /api/ed2k` | eD2K 链接文本（`?review=0\|1`） | 添加 `ed2k://\|file\|...`、`ed2k://\|server\|...` 或 `ed2k://\|serverlist\|...`。 |
| `POST /api/http` | HTTP(S) 链接（`?review=0\|1`） | 显式创建支持断点续传的 HTTP(S) 下载任务。 |
| `POST /api/torrentfile` | `.torrent` 二进制（`?review=0\|1`） | 上传本地 `.torrent` 种子文件（上限 `8 MiB`）。 |
| `POST /api/torrent` | `<cmd>:<hash>` | 单任务控制：`start`、`stop`、`delete`（停止做种 / 保留未完成文件）、`purge`（取消并删除未共享的未完成文件）、`complete`。 |
| `POST /api/torrents` | `<cmd>` | 批量任务控制（`startall`、`stopall`）。 |
| `POST /api/torrents/{hash}/prioritize` | 管理员 Profile | 将排队/暂停任务置顶至 `QueueOrder=1`，清除停滞冷却并立即抢占活跃下载槽位。 |
| `POST /api/selection` | JSON `{ hash, paths }` | 确认 `Reviewing` 状态下勾选的下载文件清单。 |
| `POST /api/file` | `<cmd>:<path>` | 任务内单文件控制（`start`、`stop`）。 |

---

## 3. 统一文件树与流式传输

| 方法与路径 | 参数 / 行为 | 说明 |
| --- | --- | --- |
| `GET /api/library` | `?path=...&q=...&sort=...&dir=asc\|desc&status=all\|completed\|incomplete&limit=...&cursor=...` | 游标分页的下载目录文件树，支持升降序参数、融合任务进度与根目录 `summary` 统计。 |
| `POST /api/library/move` | JSON `{ paths, destination }`（管理员） | 基于 `os.Root` 路径校验将已完成文件/目录安全移动至下载根目录内的目标子文件夹（拦截活跃/未完成任务、同名冲突与路径穿越）。 |
| `DELETE /api/library` | `?path=<相对路径>` | 带任务所有权感知的隔离区安全删除。 |
| `GET` / `HEAD /download/<path>` | `?audio=<streamIndex>`（可选） | 支持 `206 Partial Content` 字节范围传输与强引号 `ETag`；可选零拷贝虚拟容器音轨切换、未知长度流式传输或文件夹实时 `.zip` 打包下载。 |
| `GET /api/stream/<path>` | Range 请求头 | 正在下载中任务的顺序分片流式播放（**立即流式播放**）。 |

---

## 4. 影视发现、搜索、追剧与集成

| 方法与路径 | 参数 / 请求体 | 说明 |
| --- | --- | --- |
| `GET /api/movies` | `?q=&genre=&sort=&source=&window=&minRating=` | 当前年度电影发现目录快照与刷新状态。 |
| `GET /api/series` | `?q=&genre=&sort=&source=&window=` | 近期剧集发现目录快照。 |
| `POST /api/catalog/refresh` | — | 触发合并防抖的后台目录刷新（含冷却保护）。 |
| `GET /api/movies/poster` | `?id=...&imdb=...` | 单飞合并的海报代理接口，内置校验 IMDb ID 的多源回退。 |
| `GET /api/catalog/downloads` | `?title=&year=&imdb=&kind=` | 获取带画质评分与字幕标记的多源下载版本列表。 |
| `GET /api/catalog/metadata` | `?kind=&imdb=&title=&year=&lang=` | 获取本地化（`en` / `zh-CN`）剧情简介、导演、演员及校验后的资料来源链接。 |
| `GET /api/acquisitions` | — | 返回活跃下载/已完成/已入库项目与发现目录 ID 的映射。 |
| `GET /api/search/options` | — | 返回所有聚合搜索源、频道预设、分类及健康状态。 |
| `GET /api/search` | `?q=&channel=&category=&providers=&page=&sort=` | 去重排序后的多协议聚合搜索结果（`BitTorrent`、`eD2K`、`HTTP`）。 |
| `POST /api/search/probe` | — | 手动触发搜索站点健康探测。 |
| `GET` / `POST` / `DELETE /api/watchlist` | JSON / `?id=` | 查询、添加/更新或移除追剧关注与自动洗版规则。 |
| `GET` / `POST` / `DELETE /api/subscriptions` | JSON 规则 / `?id=` | 查询、创建/更新或删除定时 RSS/Atom（`kind: "rss"`）与搜索关键词（`kind: "search"`）自动下载订阅规则（上限 100 条）。 |
| `POST /api/subscriptions/run` | JSON `{ id? }`（可选） | 立即执行单条或全部已启用订阅规则，返回逐条 `{ ruleId, name, matched, added, lastHit, error }`。 |
| `GET` / `POST` / `DELETE /api/watch-history` | JSON / `?id=` | 跨设备同步播放断点、总时长与所选音轨索引。 |
| `GET` / `POST /api/integrations` | JSON 配置 | 读取（仅返回脱敏预览）或保存 TMDB/OMDb/OpenSubtitles/ASSRT 密钥、热重载出站代理（`http`/`https`/`socks5`/`socks5h`）、分时段限速计划、多渠道通知配置、镜像域名、自定义 HTML/RSS/Torznab 源（同源凭据绑定）与播放/自动入库开关。 |
| `POST /api/integrations/test` | JSON `{ provider, ... }` | 即时测试 `tmdb`、`omdb`、`opensubtitles`、`assrt`、`proxy` 或自定义索引源连通性（自动脱敏传输错误，并禁止跨源复用已存密钥）。 |
| `POST /api/integrations/notifications/test` | — | 向所有已配置推送渠道（HMAC Webhook、Telegram、Bark、飞书、企业微信）发送测试消息，返回脱敏后的逐渠道 `{ channel, ok, error }`。 |

---

## 5. 媒体库与规范化入库

| 方法与路径 | 参数 / 请求体 | 说明 |
| --- | --- | --- |
| `GET /api/media-library` | `?grouped=1&storage=all\|stored\|staged&location=&q=` | 列出已入库或暂存媒体条目/分组、可用媒体库位置及扫描告警。 |
| `GET /api/media-library/{id}` | — | 获取单个媒体条目或分组详情。 |
| `GET /api/media-library/{id}/previews` | — | 查询 12 帧预览图状态（`pending`/`running`/`ready`/`error`/`not-applicable`）与图片地址。 |
| `POST /api/media-library/{id}/previews` | — | 重新生成失败的 12 帧预览图。 |
| `GET /api/media-library/{id}/previews/{n}` | `n` 为 `0..11` | 获取不可变缓存的预览帧 JPEG。 |
| `GET /api/media-library/{id}/metadata` | `?q=&year=&kind=` | 检索 TMDB/TVmaze/豆瓣候选条目用于手动绑定元数据。 |
| `POST /api/media-library/{id}/metadata` | JSON 选项 | 为单文件或整部剧集持久化手动元数据覆盖。 |
| `GET /api/media-library/{id}/import` | `?category=&scope=&title=&year=&season=&episode=&location=` | **只读**规范命名预览：返回目标路径、匹配字幕、排除项及确认 `token`。 |
| `POST /api/media-library/{id}/import` | JSON `{ token, ... }` | 重算并验证预览令牌、持久化入库预留并执行无损硬链接/移动。 |
| `DELETE /api/media-library/{id}/delete` | `?scope=file\|group` | 删除单文件（`scope=file`）或整个所有权分组（`scope=group`）；返回 `204` 或 `202`（`X-Cloud-Torrent-Cleanup: pending`）。 |
| `DELETE /api/media-library/{id}/empty-parent` | — | 删除成员删除后残留的空父目录。 |
| `GET /api/media-library/{id}/playlist.m3u` | — | 生成供外部播放器（`VLC`/`IINA`/`PotPlayer`）打开的 `.m3u` 播放列表。 |

---

## 6. 播放、HLS 与字幕

| 方法与路径 | 参数 / 请求体 | 说明 |
| --- | --- | --- |
| `GET /api/media/info` | `?itemId=...` 或 `?path=...`（`&streamMode=1`） | 缓存式 `ffprobe` 探测，返回音视频/字幕流信息、章节、时长及同目录外挂字幕。 |
| `POST /api/media/prepare` | JSON `{ itemId\|path, mode: "auto"\|"transcode", audio, maxHeight, multiAudio, allowHevc, allowHevc10, allowDolbyVision, allowAv1, start }` | 启动无损 fMP4 HLS 封装（`auto`）或 GPU/CPU H.264/AAC HLS 转码（`transcode`）任务。 |
| `GET` / `DELETE /api/media/jobs/{id}` | — | 轮询 HLS 任务就绪状态/编码元数据，或立即释放任务与临时目录。 |
| `GET /media/{jobId}/{file}` | — | 提供生成的 HLS 清单（`master.m3u8`、`index.m3u8`）与 fMP4 分片（`init*.mp4`、`seg*.m4s`）。 |
| `GET /api/media/subtitles` | `?itemId\|path=&stream=<idx>&start=<秒>&cached=0\|1` | 按时间窗口秒级提取内嵌文本（`text/vtt`）或蓝光 PGS（`application/x-pgs-sup`），返回 `X-Subtitle-Complete: 0` 并在后台预热全片缓存。 |
| `GET /api/media/sidecar` | `?itemId\|path=&file=<相对路径>` | 读取同目录外挂字幕（自动将 `.srt`/`.ass`/`.ssa` 中文编码转为 WebVTT，或直出原始 `.sup`）。 |
| `GET /api/subtitles/search` | `?itemId\|path=&query=&imdbId=&season=&episode=` | 联合检索射手 SVPlayer（文件哈希免密钥）、ASSRT（可选 Token）与 OpenSubtitles（64 位 `moviehash` + IMDb/片名），返回带短期令牌的排序候选列表。 |
| `GET /api/subtitles/download` | `?id=<token>` | 下载并解压在线字幕（支持智能简体/双语压缩包选轨与中文编码识别），输出 `text/vtt; charset=utf-8`。 |
| `POST /api/subtitles/save` | JSON `{ id, itemId\|path, langCode? }` | 将解码后的 UTF-8 外挂字幕原子保存至影片同目录（返回 `{ savedPath, fileName, format, langCode }`）。 |
