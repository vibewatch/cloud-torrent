# 开发环境与工程不变量

**[English](setup.md)** · **[文档中心](../README.zh-CN.md)** · **[测试与质量保障 ->](testing.zh-CN.md)**

本指南帮助新贡献者快速搭建本地开发环境、掌握核心领域职责与不可破坏的工程不变量，以及构建与发版流程。

---

## 1. 环境准备与本地工作流

- **Go**：`go.mod` 指定的版本
- **Node.js**：当前 LTS 版本（用于 Vite + TypeScript 编译及单测/E2E，运行时无需 Node）
- **FFmpeg 与 ffprobe（推荐）**：包含 `libx264`、`aac`、`libass` 与 DejaVu 字体，用于运行真实媒体集成测试
- **Chromium / Chrome（可选）**：用于 Playwright E2E 与真实浏览器集成测试（可通过 `CHROME_PATH` 指定可执行路径）

```sh
# 1. 安装前端依赖并构建嵌入式静态资源
npm ci
npm run build

# 2. 在本地回环地址启动 Go 后端
go run ./cmd/cloud-torrent --host 127.0.0.1 --port 3000

# 3. 可选：在另一个终端启动 Vite 热更新开发服务（自动代理至 :3000）
npm run dev
```

由于 `web/embed.go` 会在编译期嵌入 `web/assets/`，每次修改 `web/src/`、`web/public/` 或前端依赖后，提交前都必须执行 `npm run build` 并一并提交更新后的 `web/assets/`，确保纯 Go 检出可直接构建。

---

## 2. 仓库目录结构

```text
cmd/cloud-torrent/      CLI 入口、默认参数与 CLI 测试
docs/                   完整双语（EN / zh-CN）用户手册、设计规范、架构、API、开发文档与截图
internal/ed2k/          纯 Go eD2K/eMule 协议、节点服务端与 MD4 分块校验
internal/engine/        统一 BitTorrent / eD2K / HTTP 任务生命周期、队列调度与状态持久化
internal/netpolicy/     DNS 校验与公网 IP 固定拨号的 SSRF 防护层
internal/server/        HTTP 路由、影视发现、聚合搜索、媒体库、规范入库、流式播放与字幕服务
third_party/torrent/    锁定版本的支持 v2 的 anacrolix/torrent 源码及本地修复
web/
  src/                  React 19 视图与严格 TypeScript 控制器（player、gpu-renderer、pgs-renderer）
  public/               静态输入与随包分发的字体/第三方许可证
  assets/               通过 //go:embed 嵌入的 Vite 生产构建产物
  index.html            Vite 入口页
  vite.config.ts        前端构建与本地 API 代理配置
scripts/                字体/许可证准备脚本（build-web.mjs）与真实服务集成测试脚本
tests/
  unit/                 Node TypeScript 单元测试（tsx --test）
  e2e/                  Playwright 浏览器测试、配置与确定性 Fixture 服务
Dockerfile              多阶段非 root Alpine 镜像构建
.goreleaser.yml         Linux / macOS / Windows 跨平台发布配置
.github/workflows/      CI 验证、漏洞扫描与镜像/二进制发版工作流
```

---

## 3. 领域所有权边界

Cloud Torrent 是**按领域组织的单体应用**，而非微服务。保持 `internal/server` 与 `web/src/app.tsx` 为轻量编排层，不在路由层或展示层复制领域状态机：

| 模块 | 权威职责 | 禁止越权决定 |
| --- | --- | --- |
| `internal/ed2k` | eD2K 线协议（`0xE3`/`0xC5`/`0xD4`）、RC4 TCP 与加密 KAD v2 UDP 混淆、`9.728 MiB` MD4 + `180 KiB` 分块校验、服务器/节点/KAD 协议与 `server.met` 解析 | 文件系统策略、HTTP 路由、UI 状态 |
| `internal/engine` | BT/eD2K/HTTP 任务身份、根目录/符号链接隔离打开、校验字节、并发调度、`state.json` | 媒体库归属、UI 导航 |
| `release_catalog.go`、`movies.go`、`series.go`、搜索源 | 可重建的发现快照、校对元数据、排序片源列表 | 本地文件是否存在或可安全删除 |
| `media_library.go`、`media_discovery.go`、`media_import.go`、`media_archive*.go` | 采集关联、文件身份、只读入库预览与令牌预留、原子搬移、12 帧预览与删除生命周期 | 仅凭种子百分比推断文件就绪 |
| `files.go`、`library.go` | 根目录隔离浏览、游标分页、所有权感知的隔离区删除 | 绕过引擎校验或已保护媒体库根目录 |
| `media.go`、`media_audio_select.go`、`media_subtitles*.go` | 有界 `ffprobe`、虚拟文件头切轨、HLS 转封装/转码、窗口/缓存字幕提取 | 持久化媒体所有权 |
| `internal/netpolicy` | 对直连及经代理转发的外部 HTTP / Tracker / WebSeed / 索引源强制公网单播 IP | BT 局域网节点互联或站点排序 |
| `web/src` | React 视图展示、表单草稿、焦点/选区与客户端 GPU/DSP/PGS 渲染 | 文件权威就绪态或超时后的变更成功判定 |

---

## 4. 核心工程不变量

### 锁顺序与并发隔离
- **加锁顺序**：同时需要两把锁时，必须先获取 `Server.opMu` 再获取 `mediaLibraryManager.mu`。严禁在持锁期间执行网络 I/O、FFmpeg 调用或等待预览协程取消。
- **目录调度锁**：`catalogScheduleMu` 仅保护调度状态与唤醒通道，绝不跨网络 I/O 持有或在其内部获取 `catalogRefreshMu`。
- **出站并发配额**：所有外部站点请求必须走 `acquireProviderRequest`（共 `12` 槽位）；后台目录刷新、元数据补全与健康探测必须标记 `catalogProviderRequest{}`（最多占 `6` 槽位），确保交互请求始终有保底带宽。
- **诊断锁纪律**：诊断读取器一次只持有一把领域锁，拷贝聚合计数后立即释放，再读取下一领域。

### 存储、持久化与独立状态轴
- **三目录零重叠**：`config`、`downloads` 与 `media` 在 `filepath.EvalSymlinks` 后必须互不重叠。持久引擎与集成状态统一存于 `config/state/`，严禁写入 `Downloads`。
- **脏写优化与强耐久**：`media-library.json` 是权威用户数据（文件损坏应启动失败而非静默清空）。纯内存 `lastSeenAt` 心跳不触发 `fsync`；保存失败必须回滚内存清理并在下轮重试。
- **独立状态轴**：内容就绪、预览状态（`pending -> running -> ready|error` 且就绪须恰好 12 帧；音频为 `not-applicable`）、入库预留与删除状态（`active -> deleting -> deleted`）彼此独立，不得混为一谈。
- **存储边界路径校验**：磁链元数据路径必须在引擎存储初始化边界完成校验，防止异步元数据提前创建零字节越权文件。
- **自动完成顺序**：当做种关闭且 `CompletedRetentionHours == 0` 时，必须先完成媒体库目录归属核对，再调用 `Engine.CompleteTorrent`。

### 前端与播放不变量
- **React 所有权**：React 管理外层壳与动态视图；命令式 DOM 操作仅限控制器（`player.ts`、`ui-controls.ts`），不得覆盖 React 子节点或事后改写文本。复移已有 `media-player-slot` 容器而非反复销毁重建 Video.js。
- **浏览器渲染字幕**：切换字幕绝不触发服务端转码或画面烧录。启用 WebGPU/WebGL2 画布时，底层 `.vjs-tech` 必须保持 `opacity: 0.001`，防止浏览器暂停硬件视频解码。
- **强 ETag 保障拖动**：可拖动媒体端点在 `http.ServeContent` 前必须设置强引号 `ETag`（`"..."`，严禁 `W/"..."`），确保 `If-Range` 拖动保持 `206 Partial Content`。
- **确认入库归属控制器**：确认后的 `POST /api/media-library/{id}/import` 请求归属媒体控制器托管，离开检查页不得取消在途入库锁跟踪或吞掉延迟失败。

---

## 5. 构建、依赖与版本规范

```sh
# 构建本地二进制
go build -o cloud-torrent ./cmd/cloud-torrent

# 构建 Docker 镜像
docker build -t cloud-torrent .

# 构建跨平台发行快照
goreleaser build --snapshot --config .goreleaser.yml
```

- **锁定引擎源码**：`third_party/torrent` 保存支持 v2 的 `anacrolix/torrent` 本地源码及修复说明（见 `third_party/README.md`）。保留 BitTorrent v1 与混合协议支持（仍为活跃标准）；在 DHT 上游移除 `Settish.Iter` 前保持 `github.com/anacrolix/stm v0.5.0`。
- **分支流程**：日常开发在 `dev`。指向 `dev` 的 PR 仅运行受影响的 CI 层，并始终提供稳定的 `CI gate`；合并后的 `dev` push 只更新唯一的滚动 `dev -> main` Release PR。`dev -> main` PR 与 tag 始终运行完整受保护分支 CI，只有合并后 `main` CI 成功才触发自动发布流程。
- **版本号策略（`0.1.N`）**：发布流程确认通过测试的 `main` 提交确实来自已合并 PR 后自动递增修订号，同步更新 `cmd/cloud-torrent/main.go`、`mobile/pubspec.yaml`、`deploy/docker-compose.yml` 与 [`CHANGELOG.md`](../../CHANGELOG.md)，再创建对应的 `v0.1.N` 标签，由标签 CI 完成发布。
- **原子发布**：tag 先创建草稿 Release，再并行构建桌面、移动端和镜像；所有产物与校验和就绪后才公开。如果 `main` 分支保护拒绝直接版本提交，流程会创建自动合并的同步 PR；tag 仍显式触发 CI，不受 GitHub 工作流递归限制影响。
- **发布产物**：桌面端仅保留 Linux、macOS、Windows 的 `amd64` 与 `arm64`，统一命名为 `cloud-torrent_<版本>_<系统>_<架构>`；移动端保留 Android arm64 APK、通用 APK 和未签名 iOS IPA，使用相同版本化命名，不再重复产出 32 位和逐 ABI 包。
