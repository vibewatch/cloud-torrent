# 测试金字塔、基准测试与 CI

**[English](testing.md)** · **[<- 开发与工程约束](setup.zh-CN.md)** · **[文档中心](../README.zh-CN.md)**

Cloud Torrent 通过五层互补的自动化验证保障质量——从毫秒级单元测试、Go 竞态/模糊测试，到无 Mock 的真实 FFmpeg + Chromium 集成测试。

```mermaid
flowchart TB
    L1["1. 静态检查\ntsc --noEmit · go vet ./..."]
    L2["2. 单元测试与 Go 竞态检测\nnpm test (tsx) · go test -race -count=1 ./..."]
    L3["3. 协议模糊测试与性能基准\nFuzzED2KProtocolParsers · FuzzMediaBinaryAndSubtitleParsers · -benchmem"]
    L4["4. 真实媒体端到端集成\nnpm run test:integration (真实 Go 二进制 + FFmpeg + Chrome)"]
    L5["5. 全量 Playwright 浏览器矩阵\nnpm run test:e2e (500+ 用例 · 桌面/移动端 · 中/英文)"]
    L1 --> L2 --> L3 --> L4 --> L5
```

---

## 1. 常用命令速查

| 层级 | 命令 | 覆盖内容 |
| --- | --- | --- |
| **前端构建与类型检查** | `npm run build` | 严格 `tsc --noEmit`、字体/许可证准备（`scripts/build-web.mjs`）、Vite 生产打包至 `web/assets/`。 |
| **前端单元与门禁测试** | `npm test` | `tsx --test tests/unit/*.test.mjs`：设计系统 CSS 令牌守卫（禁止原生 `prompt`/`confirm`/`alert`、标准响应式断点白名单、SVG 关闭图标、Web↔Flutter 令牌对齐）、`zh-CN` 译文完整性、中英双语文档与死链校验（`docs.test.mjs`）、PGS WASM 解码、字幕转换、自定义搜索历史与前端埋点脱敏。 |
| **Go 静态与竞态测试** | `go vet ./... && go test -race -count=1 ./...` | 全部 6 个 Go 包（`cmd/cloud-torrent`、`internal/ed2k`、`internal/engine`、`internal/netpolicy`、`internal/server`、`web`），零数据竞争容忍并在 CI 输出覆盖率摘要。 |
| **Flutter 移动端测试** | `cd mobile && flutter analyze --fatal-infos && flutter test --coverage` | 零警告静态分析、模型/API/跨端令牌对齐单测，以及 Downloads、Discover、Resource Search 核心页面 Widget 测试。 |
| **Playwright E2E 矩阵** | `npm run test:e2e` | 按功能域拆分的确定性浏览器测试套件（`tests/e2e/*.spec.mjs`），覆盖桌面（`1280×900`）与移动（`390×844` / `320px`）、中英双语、浅/深色主题、四页吸顶、自定义搜索历史、下载、搜索、追剧、媒体库与播放器。 |
| **真实服务集成测试** | `npm run test:integration` | 使用真实 `ffmpeg` 生成 16 秒 MP4/MKV/FLAC/字幕样本，编译并启动真实 Go 服务，校验 `/metrics`、`/api/telemetry`、安全响应头及无 Mock 的 Chrome 播放、规范入库与 `SIGTERM` 优雅停机测试并自动清理。 |

---

## 2. 日常迭代时的精准定向运行

修改代码期间优先运行覆盖变更的最小命令，全部通过后再跑完整套件：

```sh
# 定向运行 Go 竞态测试
go test -race ./internal/server -run 'TestMedia|TestAudio|TestImport'
go test -race ./internal/engine -run 'TestStorage|TestScheduler'
go test -race ./internal/ed2k -run 'TestPeer|TestHash'

# 定向运行单个前端单测文件
npx tsx --test tests/unit/design-system.test.mjs

# 定向运行 Playwright E2E（可用 CHROME_PATH 指定浏览器路径）
CHROME_PATH=/path/to/chrome npm run test:e2e -- tests/e2e/ui-player-commercial.spec.mjs -g 'player|subtitle'

# 向真实服务集成测试透传 Playwright 参数
npm run test:integration -- --workers=1
```

> **安全准则**：切勿将变更测试指向生产环境实例或真实用户下载目录。所有测试均使用独立 `t.TempDir()` 或退出即清理的临时目录。

---

## 3. 模糊测试、性能基准与低内存验证

### 协议与二进制模糊测试（Fuzzing）

针对不受信任的外部输入（eD2K 线协议与链接、Matroska EBML / MP4 `moov` 虚拟音轨重写器、字幕字符集与 ASS 转换器）执行模糊测试：

```sh
go test ./internal/ed2k -fuzz=FuzzED2KProtocolParsers -fuzztime=15s
go test ./internal/server -fuzz=FuzzMediaBinaryAndSubtitleParsers -fuzztime=15s
```

### 性能微基准测试

覆盖 8,192 分片 / 512 文件合成种子快照、直读就绪检查与堆采样（同时关注耗时 `ns/op` 与内存分配 `B/op`）：

```sh
go test ./internal/engine ./internal/server -run '^$' \
  -bench 'BenchmarkGetTorrents|BenchmarkGetTorrentSummaries|BenchmarkGetTorrentFiles|BenchmarkFilesReady|BenchmarkReadinessViaSnapshot|BenchmarkHeapSampling' \
  -benchmem -count=3
```

### 低内存档位回归

修改种子并发或缓存策略后，在受限堆内存下验证引擎与服务测试：

```sh
GOMEMLIMIT=128MiB go test ./internal/engine ./internal/server
GOMEMLIMIT=256MiB go test ./internal/engine ./internal/server
```

### 真实公网源冒烟测试（手动开启）

CI 默认跳过依赖公网的站点探测，本地可按需启用：

```sh
CLOUD_TORRENT_LIVE_SEARCH=1 go test -v ./internal/server -run TestLiveSearch
CLOUD_TORRENT_LIVE_POSTERS=1 go test -v ./internal/server -run TestLivePoster
```

---

## 4. CI 与容器发布门禁

GitHub Actions（`.github/workflows/`）自动校验：

1. **Go 校验**：`go vet ./...`、全量 `go test -race ./...` 与可达 Go 漏洞扫描。
2. **前端校验**：`npm ci`、`npm run build`（确保仓库内 `web/assets/` 最新）、`npm test` 与依赖安全审计。
3. **浏览器测试**：同时运行确定性 Playwright E2E（`npm run test:e2e`）与真实媒体集成测试（`npm run test:integration`，含 `SIGTERM` 优雅退出验证）。
4. **容器与多架构验证**：禁止为 BuildKit `TARGETOS`/`TARGETARCH` 设置默认值，校验镜像内实际二进制架构，并验证 `ffmpeg`、`ffprobe`、字体、`/readyz` 健康探针与非 root（`10001:10001`）运行态。
