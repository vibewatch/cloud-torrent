# 参与贡献（Contributing）

**[English](CONTRIBUTING.md)** · **[文档中心](docs/README.zh-CN.md)** · **[安全策略](SECURITY.md)** · **[开发与工程约束](docs/development/setup.zh-CN.md)** · **[测试与质量保障](docs/development/testing.zh-CN.md)**

欢迎参与 Cloud Torrent 的开发与改进。本项目是一个处于活跃迭代期的**单二进制 Go + React 19** 应用，优先保持架构简洁清晰，不保留已废弃的历史兼容层。

## 快速上手

需要 `go.mod` 中指定的 Go 版本与当前 Node.js LTS：

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1
```

前端开发时可在另一个终端运行 `npm run dev`，通过 Vite 代理访问 `:3000` 上的 Go 服务，无需每次修改 UI 都重新编译 Go。修改 `web/src/` 后，提交前务必执行 `npm run build` 更新嵌入式的 `web/assets/`。

## 必读开发文档

为了避免文档过于臃肿，详细的工程规范已拆分至 `docs/`：

1. **[开发与工程约束](docs/development/setup.zh-CN.md)** — 仓库布局、模块职责边界、持久化与锁不变量、依赖管理、以及补丁版本号发版规范（`0.1.N`）。
2. **[产品 UX 与设计系统](docs/design/design-system.zh-CN.md)** — `web/src/tokens.css` 语义令牌规则（控件字号不低于 `14px`）、静默降级原则、播放器 OSD 极简约束与中英文术语表。
3. **[系统架构总览](docs/architecture/overview.zh-CN.md)** — 多协议引擎（BT/eD2K/KAD/HTTP）、并发隔离、媒体入库管线、客户端优先 GPU/DSP/PGS 播放管线与 SSRF/凭据安全边界。
4. **[测试与质量保障](docs/development/testing.zh-CN.md)** — 单元、竞态、模糊、基准、Playwright E2E 与真实 FFmpeg 集成测试命令。
5. **[安全策略](SECURITY.md)** 与 **[生产运维手册](docs/guide/production-operations.zh-CN.md)** — 纵深安全不变量（`netpolicy`、出站代理 SSRF、凭据同源隔离）与生产部署标准。

## 提交前验证清单

```sh
npm run build
npm test
go vet ./...
go test -race -count=1 ./...
npm run test:e2e
npm run test:integration
```

- 修改任何文案或界面功能时，请同步更新 `web/src/zh-CN.ts`（双语）与对应中英文文档。
- 提交变更时，若涉及前端源码或依赖变更，请一并提交重新生成的 `web/assets/`，确保纯 Go 环境可直接构建。
- 所有新增功能或修复均需补充贴合行为的最小回归测试，不提交临时产物（`dist/`、`test-results/`、`tests/.browser-work/`）。
