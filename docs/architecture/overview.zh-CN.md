# 系统架构总览

**[English](overview.md)** · **[文档中心](../README.zh-CN.md)** · **[HTTP API 参考 ->](api.zh-CN.md)**

本文档介绍 Cloud Torrent 的单二进制运行时拓扑、代码包边界、多协议传输引擎、出站并发隔离、媒体库入库管线、客户端优先播放架构、存储布局与安全边界。

---

## 1. 高层运行时拓扑

Cloud Torrent 编译为**单个静态 Go 可执行文件**（`CGO_ENABLED=0`），通过 `web/embed.go` 内嵌 React 19 + 严格 TypeScript + Video.js 前端产物。服务器上可选安装 `ffmpeg` 与 `ffprobe`，用于容器探测、虚拟/HLS 多音轨切换、内嵌字幕提取、12 帧预览图采样与硬件加速兜底转码。

```mermaid
flowchart TB
    subgraph Browser["浏览器运行时 (React 19 + TypeScript + Video.js)"]
        UI["AppShell 与五大视图\n(影视发现 · 资源搜索 · 下载 · 媒体库 · 设置)"]
        Player["播放器控制器\n(直连 Range / 虚拟音轨 / MSE HLS / 观看记录)"]
        GPU["三级视频 GPU 管线\n(系统硬解直通 -> WebGPU WGSL -> WebGL2 GLSL)"]
        DSP["Web Audio API 音效图\n(5.1 下混 -> 300% 增益 / 5段EQ / 空间声场 / 延迟)"]
        PGS["字幕引擎\n(SRT/VTT/ASS + WebAssembly PGS 图形字幕画布)"]
        UI --> Player
        Player --> GPU
        Player --> DSP
        Player --> PGS
    end

    subgraph GoBinary["Cloud Torrent 单二进制服务"]
        HTTP["HTTP/TLS 服务与内嵌静态缓存\n(internal/server + web/embed)"]
        Catalog["影视发现、追剧、元数据与聚合搜索\n(33+ 源 · 自定义 HTML/RSS/Torznab · 并发信号量)"]
        MediaLib["媒体库与规范入库规划器\n(扫描器 · 12帧预览 · 确认令牌预留)"]
        MediaStream["播放与字幕服务\n(虚拟 EBML/MP4 切轨 · fMP4 HLS · NVENC/QSV/VAAPI · 窗口字幕)"]
        Engine["统一传输引擎与队列调度器\n(internal/engine)"]
        BT["BitTorrent v1/v2/混合\n(third_party/torrent)"]
        ED2K["纯 Go eD2K / eMule 客户端与服务端\n(internal/ed2k)"]
        DLHTTP["分段续传与流式 HTTP 引擎"]
        NetPol["SSRF 防护与公网 IP 固定拨号\n(internal/netpolicy)"]

        HTTP --> Catalog
        HTTP --> MediaLib
        HTTP --> MediaStream
        HTTP --> Engine
        Engine --> BT
        Engine --> ED2K
        Engine --> DLHTTP
        Catalog --> NetPol
        DLHTTP --> NetPol
        ED2K --> NetPol
    end

    subgraph Storage["三目录隔离卷与临时缓存"]
        Cfg["/config\n设置、发现缓存、媒体库索引、\n任务状态与分片校验库"]
        Dl["/downloads\n活跃暂存下载 &\n.cloud-torrent/deleting"]
        Med["/media\n规范电影 / 剧集 / 音乐库\n(同卷硬链接或 fsync 原子写)"]
        Cache["<cacheRoot>\n临时 HLS 分片 &\n512 MiB 上限字幕缓存"]
    end

    Browser <-->|"JSON API + 206 Range + HLS"| HTTP
    GoBinary --> Cfg
    GoBinary --> Dl
    GoBinary --> Med
    MediaStream --> Cache
```

---

## 2. 仓库目录与包职责

| 目录 | 核心职责 |
| --- | --- |
| `cmd/cloud-torrent/` | 命令行参数/环境变量解析（`opts`）、`ldflags` 版本号注入与 `server.Server.Run` 启动入口。 |
| `internal/ed2k/` | 纯 Go eDonkey2000 / eMule 与 Kademlia v2 协议栈（`0xE3`/`0xC5`/`0xD4` zlib 压缩包）、RC4 TCP 与加密 KAD v6+/v8 UDP 协议混淆、TCP/UDP 服务器登录/搜索/查源、`KADEMLIA_FIREWALLED2_REQ`/`OP_KAD_FWTCPCHECK_ACK`、SX2 v3/v4 节点交换、大文件 64 位指令（`0xA1`/`0xA2`/`0xA3`）、`9.728 MiB` MD4 校验及 `server.met(.gz)` / `nodes.dat` v2 解析。 |
| `internal/engine/` | 统一 BitTorrent 与外部传输（`ed2k`、`http`）生命周期、并发队列调度、BT v1/v2/混合身份合并、根目录隔离的分片缓存、持久化 P2P 身份与节点缓存（`p2p-identity.json`、`bt-dht-nodes.json`、`kad-nodes.json`、`ed2k-servers.json`）、顺序流式读取（`OpenStreamReader`）与状态持久化（`config/state/state.json`）。 |
| `internal/netpolicy/` | SSRF 防护层：对直连、出站代理、重定向、索引源、HTTP 下载、WebSeed、推送通知与海报/字幕抓取统一执行 DNS 校验与公网单播 IP 固定拨号（`DialContext`、`WrapDialContext`、`ValidatePublicHost`）。 |
| `internal/server/` | HTTP API 与静态/Range 文件服务、BT/eD2K/KAD 聚合搜索与 EWMA 健康探测、热重载出站代理、RSS/关键词订阅、分时段限速、多渠道消息通知、影视目录与中文元数据补全、追剧自动洗版、媒体库扫描与令牌入库、虚拟 EBML/MP4 音轨切换、fMP4 HLS/GPU 转码、窗口字幕提取与射手/ASSRT/OpenSubtitles 服务。 |
| `third_party/torrent/` | 锁定版本的支持 v2 的 `anacrolix/torrent` 源码，含 `ReleaseCompletedFiles` 句柄释放、BEP-52 混合处理与 mmap/IO 安全修复。 |
| `web/src/` | React 19 视图与严格 TypeScript 命令式控制器（`player.ts`、`gpu-renderer.ts`、`pgs-renderer.ts`、`codec-capabilities.ts`、`ui-controls.ts`）。 |
| `web/assets/` | 随仓库提交的 Vite 生产构建产物，通过 `//go:embed` 嵌入并预计算 gzip 缓冲与不可变缓存头。 |

---

## 3. 多协议传输引擎（`internal/engine` & `internal/ed2k`）

- **规范传输身份**：
  - BitTorrent v1（40 位 `btih`）、v2（64 位 `btmh`）与混合种子会合并为单一任务并保留双哈希别名索引。
  - `ed2k://` 与 `http(s)://` 任务基于规范键（`ed2k|<小写md4>|<字节数>` 或归一化 URL）生成确定性 40 位 SHA-1 标识，支持幂等重加与多源/WebSeed 合并。
- **队列调度器（`scheduler.go`）**：执行 `MaxActiveDownloads`（`0` 表示不限）。等待元数据的磁链（`Info() == nil`）与待选文件任务（`Reviewing == true`）不占用下载并发槽位；所选文件校验完成后（`SelectedReady`）即便继续做种也会立即释放下载槽位。
- **分片校验隔离与句柄释放（`ReleaseCompletedFiles`）**：分片状态存放在 `config/state/pieces/<download-root-id>/`。某文件触及的全部校验片（含边界共享片）通过后即释放空闲文件句柄与 mmap，同时保留活跃 `OpenStreamReader` 并在做种上传时按需重新打开。
- **未解析磁链隔离**：尚未拿到元数据的磁链（`Info() == nil`）仅保护下载根目录与引擎状态目录，绝不阻塞删除或入库下载目录中的其他无关文件。
- **纯 Go eD2K / KAD v2 与断点续传 HTTP**：
  - 引擎将 eD2K 入站 TCP Peer 监听与持久化 Kademlia v2 UDP 节点统一绑定在 `IncomingPort + 1`（默认 `50008/tcp+udp`），并持久化节点身份（`p2p-identity.json`）与优质引导节点缓存（`bt-dht-nodes.json`、`kad-nodes.json`、`ed2k-servers.json`）。
  - eD2K 支持 RC4 TCP 与加密 KAD v6+/v8 UDP 协议混淆、HighID 连通探测、LowID/Buddy 回调、SX2 v3/v4 节点交换、`9,728,000` 字节 MD4 校验与 `180 KiB` 块级位图断点续传、`>4 GiB` 64 位大文件指令（`0xA1`/`0xA2`/`0xA3`）、最多 `4` 个并行 `s=` HTTP WebSeed（强制校验 `206 Content-Range`）与最多 `512` 个节点源，并在开启 `EnableUpload` 时响应上传。
  - HTTP(S) 对支持 `Accept-Ranges: bytes` 的资源执行持久化分段续传；对无 `Content-Length` 的分块流诚实展示已收字节与不确定进度（`SizeKnown == false`、`Percent = 0`），绝不误报 `100%`。

---

## 4. 发现、聚合搜索与出站并发隔离

```mermaid
flowchart LR
    Interactive["交互请求\n(搜索 / 海报 / 元数据 / 字幕)"] --> Pool["acquireProviderRequest\n(总计 12 个出站并发槽位)"]
    Background["后台任务\n(目录刷新 / 元数据补全 / 健康探测)"] --> Cap["后台配额上限\n(最多占用 6 / 12 槽位)"]
    Cap --> Pool
    Pool --> Health["EWMA 健康度与域名冷却门禁\n(provider-health.json)"]
    Health --> Net["netpolicy 公网 IP 固定拨号"]
    Net --> Upstream["33+ 内置站点 +\n自定义 HTML / RSS / Torznab"]
```

- **交互请求保底配额（`search.go`）**：所有后台抓取与探测上下文均标记 `catalogProviderRequest{}`，最多占用 `12` 个共享出站槽位中的 `6` 个，保障前端实时搜索、海报与详情响应不被后台任务饿死。
- **EWMA 健康与冷却故障转移（`search_health.go`、`tracker_health.go`）**：不可达或受阻域名进入指数冷却（上限 `6h`）并自动切换镜像域名；BEP-15 UDP 与 HTTPS Tracker 探测器持续维护活跃 Tracker 池自动注入磁力链接。
- **单飞海报与元数据解析（`movie_posters.go`、`catalog_metadata*.go`）**：冷启动并发海报请求通过 `moviePosterFlight` 合并，严格校验 IMDb ID 后缓存；仅当所有等待的客户端全部断开时才取消上游请求。

---

## 5. 媒体库扫描与持久化入库管线

- **安全扫描与脏写优化（`media_discovery.go`、`media_library.go`）**：非任务直接拷入目录的文件需连续两次扫描尺寸与 `mtime` 一致才视为就绪。仅刷新内存 `lastSeenAt` 心跳绝不触发 `fsync` 落盘；快照保存失败时自动回滚内存清理并在下轮重试。
- **崩溃安全规范入库（`media_import.go`、`media_archive*.go`）**：
  1. 只读预览计算点分隔规范路径、配套字幕与排除花絮，并生成绑定源文件指纹的确认令牌。
  2. `POST /api/media-library/{id}/import` 重新校验令牌与零目标冲突，**先持久化预留记录**再执行同卷硬链接或跨卷临时文件 + `fsync` + 原子重命名，保留稳定 ID 与 12 帧预览，最后停止已完成做种任务并清理空目录。
- **隔离区安全删除（`files.go`）**：删除文件/文件夹时先原子移入同卷 `.cloud-torrent/deleting/` 隔离区，再有界后台清理。

---

## 6. 客户端优先播放、字幕与 GPU 管线

- **三级流媒体交付（`codec-capabilities.ts`、`media.go`、`media_audio_select.go`）**：
  1. **Tier 1A — 原画直连**：HTTP `206 Partial Content` 分段传输，响应头设置强引号 `ETag`（`"..."`，严禁弱 `W/"..."`），确保 Go `http.ServeContent` 处理 `If-Range` 拖动时保持 `206` 而非退化为 `200 OK`。
  2. **Tier 1B — 零拷贝虚拟文件头切音轨（`?audio=N`）**：在内存中重排 Matroska EBML `TrackEntry`（重算 CRC-32）或 MP4 `moov` `tkhd` 启用标志且保持文件总字节数不变，毫秒级切换多音轨且零磁盘缓存。
  3. **Tier 2 — 无损多音轨 fMP4 HLS（`-c:v copy`）**：原样封装 H.264、8/10-bit HEVC（`hvc1`）、杜比视界（`dvh1`）或 AV1，直接从 `init*.mp4` 提取精确 RFC-6381 `CODECS` 并输出可选 `#EXT-X-MEDIA:TYPE=AUDIO` 音轨清单。
  4. **Tier 3 — 硬件加速转码**：按需回退至 `h264_nvenc` / `h264_qsv` / `h264_vaapi` / VideoToolbox / `libx264`，临时分片存于 `<cacheRoot>/cloud-torrent-media` 并受剩余磁盘保护。
- **窗口字幕与 WASM 蓝光 PGS（`media_subtitles.go`、`pgs-renderer.ts`）**：按当前播放时间秒级切片返回（`X-Subtitle-Complete: 0`），后台预热有界 `512 MiB` `<cacheRoot>/subtitles` 全片缓存并无感升级（`?cached=1`）；蓝光 PGS（`hdmv_pgs_subtitle`）经内联 WebAssembly RLE + BT.709 YCbCrA 直接绘制在浏览器 `#player-bitmap-captions` 画布上。
- **三级 GPU 视频管线与 Web Audio 音效（`gpu-renderer.ts`、`player.ts`）**：
  - **Tier 0** 在画质参数中性时休眠，让系统合成器直通硬件图层省电并保留原生 HDR。
  - **Tier 1（WebGPU WGSL）** 通过零拷贝 `importExternalTexture`（`display-p3`/`rgba16float`）执行 CAS 锐化、16 位 IGN 去色带、ACES HDR 色调映射、Catmull-Rom 超分、180°/360° VR 与流光溢彩。
  - **Tier 2（WebGL2 GLSL ES 3.00）** 作为平滑回退，同时保持 `.vjs-tech` 为 `opacity: 0.001` 防止浏览器挂起硬件视频解码。
  - **Web Audio DSP** 在 `ChannelSplitterNode` 之前显式插入 2 声道 `'speakers'` 下混节点，确保 5.1/7.1 中置人声完整保留。

---

## 7. 存储布局与安全边界

```text
<config-dir>/                         # 权威状态目录（建议定期备份）
├── cloud-torrent.json                # 系统设置与存储根目录
├── media-catalog.json                # 可重建的影视发现缓存
├── media-library.json                # 权威媒体库记录与入库预留
├── media-previews/                   # 每部影片 12 帧预览 JPEG
└── state/
    ├── state.json                    # 传输会话状态、incompleteFiles 与 180 KiB eD2K 位图
    ├── pieces/<download-root-id>/    # 根目录隔离的 BT 分片校验库
    ├── integrations.json             # API 密钥、出站代理、自定义索引源、限速计划与推送通知
    ├── provider-health.json          # EWMA 站点健康度与冷却状态
    ├── tracker-health.json           # 活跃 Tracker 探测记录
    ├── watchlist.json                # 追剧关注列表
    ├── subscriptions.json            # 定时 RSS/Atom 与搜索关键词自动订阅规则
    ├── watch-history.json            # 跨设备观看进度与音轨偏好
    ├── p2p-identity.json             # 持久化 eD2K UserHash 与 KAD v2 节点 ID
    ├── bt-dht-nodes.json             # BitTorrent Mainline DHT 优质节点缓存
    ├── kad-nodes.json                # 已验证 KAD v2 联系人缓存
    └── ed2k-servers.json             # 学习/导入的 eD2K 服务器表与退避状态

<downloads-dir>/                      # 暂存下载目录 + .cloud-torrent/deleting/
<media-dir>/                          # 规范化 Movies/ TV/ Music/ 媒体库目录
<cache-root>/cloud-torrent-media/     # 临时 HLS jobs/ + 512 MiB 上限 subtitles/
```

### 安全与稳定性防线

完整威胁模型与漏洞上报流程见 [SECURITY.md](../../SECURITY.md)，核心运行时防线如下：

- **SSRF 与出站代理防护（`internal/netpolicy`、`outbound_proxy.go`）**：对重定向、HTTP 下载、WebSeed、自定义索引源、推送通知、字幕与海报抓取统一执行公网单播校验；拒绝回环、RFC 1918 私网、链路本地、云元数据、IPv6 Zone ID、RFC 2765 SIIT（`::ffff:0:0:0/96`）、内网后缀（`.local`、`.internal`、`.lan` 等）、单段主机名与非规范数字/八进制/十六进制 IPv4 字面量。代理模式下的 `http`/`https`/`socks5h` 通过 `publicHostRoundTripper` 在首跳与每一跳重定向校验公网目标，`socks5` 则通过 `netpolicy.WrapDialContext` 本地解析并固定公网 IP。ASSRT 字幕下载额外限制为 HTTPS `assrt.net`/`assrt.org` 域名白名单。
- **凭据同源隔离与脱敏（`integrations.go`、`notifications.go`）**：自定义索引源保存的 `APIKey`/`Cookie` 严格绑定至 `(scheme, host, effectivePort)` 同源（`sameCustomIndexerOrigin`），修改目标源时自动清空旧凭据；推送通知、自定义索引源、ASSRT 与代理测试中的 `*url.Error` 传输错误均经脱敏处理后再写入日志或返回 HTTP 响应，防止令牌与 Webhook 密钥泄露。
- **文件系统与符号链接隔离**：拒绝 `..` 越权、隐藏路径、符号链接逃逸（外部流读取时校验 `os.SameFile`）以及三目录重叠；磁链路径在存储初始化边界即完成校验。
- **HTTP 加固与有序停机**：恒定时间 SHA-256 基础认证（`subtle.ConstantTimeCompare`）、同源写校验、严格 CSP（`object-src 'none'; frame-ancestors 'none'`）、`32 KiB` 请求头上限、`10s` 读头超时、`30s` 请求体截止（`8 MiB` 上限）、Panic 恢复、结构化 JSON `slog` 追踪（`X-Request-ID`、`traceparent`），以及收到 `SIGINT`/`SIGTERM` 时有序排空后台协程、刷新 P2P 缓存并保存引擎状态。
