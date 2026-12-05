# 产品 UX 与设计系统规范

**[English](design-system.md)** · **[文档中心](../README.zh-CN.md)** · **[系统架构总览](../architecture/overview.zh-CN.md)**

本文档定义 Cloud Torrent 的产品理念、信息架构、视觉令牌体系（`web/src/tokens.css`）、静默降级（Calm UI）原则、无障碍交互约定与中英文术语契约。

---

## 1. 核心设计原则

1. **前台通俗易懂，后台可观测性完备**：界面一律使用直白语言（如 `原画`、`兼容模式播放`、`清晰人声`、`HDR 平衡`），不向用户暴露 FFmpeg 参数或爬虫报错；详细管线日志写入结构化服务日志（`[playback]`、`[playback-client]`）与脱敏 `/api/diagnostics`。
2. **客户端优先处理**：画面调色、锐化、去色带、HDR 色调映射、VR 投影、流光溢彩、Web Audio 音效、虚拟文件头音轨切换以及 SRT/ASS/WebAssembly 蓝光 PGS 字幕全部在浏览器完成，仅在必要时启用服务端转码。
3. **显式、无损的文件所有权**：下载、检查、播放与规范入库彼此解耦。修改路径绝不私自搬移文件；后台扫描绝不擅自重命名已入库媒体。
4. **图标化精简界面**：密集列表与播放器工具栏采用 `24×24` 线框图标（`web/src/icons.tsx`）配以无障碍 `aria-label` 与悬停提示（`title` / `data-tooltip`），兼顾桌面宽屏与 `320px` 窄屏手机。
5. **单二进制完全自包含**：零外部 CDN 或字体请求，本地打包可变字体（`Mona Sans` + Unicode 分片 `Noto Sans SC`）并内嵌至 Go 可执行文件。
6. **原生双语对等（`en` 与 `zh-CN`）**：英文与简体中文在文案、短标签徽章、元数据回退与字幕解码上享有同等一等公民体验。

---

## 2. 信息架构与生命周期导航

```mermaid
flowchart LR
    A["影视发现\n(?view=movies)"] -->|"选版 / 追剧关注"| C["文件与下载\n(/?view=library)"]
    B["种子搜索\n(?view=discover)"] -->|"添加链接 / 选文件"| C
    C -->|"检查 -> 预览 -> 确认入库\n(或自动入库)"| D["媒体库\n(?view=media)"]
    C -.->|"直连 / 边下边播"| P["影院播放器"]
    D -->|"继续观看 / 片库播放"| P
```

| 视图路由 | 桌面端名称 | 移动端名称 | 职责边界 |
| --- | --- | --- | --- |
| `?view=movies` | **影视发现** | **发现** | 当年新片/剧集海报墙与追剧关注，绝不暴露服务器磁盘路径。 |
| `?view=discover` | **种子搜索** | **搜索** | 按领域频道预设跨多协议聚合检索资源。 |
| `/?view=library`（默认） | **文件与下载** | **文件** | 融合活跃下载、做种任务、下载目录树以及媒体检查与入库入口。 |
| `?view=media` | **媒体库** | **媒体库** | 纯已入库电影/剧集/音乐画廊（`storage=stored`），无暂存与入库杂项。 |
| `?view=settings` | **设置** | **设置** | 四个清晰标签页 + 吸底未保存更改提示与保存条。 |

### 网络连接卫生
离开 **影视发现** 或打开影片详情弹窗时，自动取消未完成的背景墙海报加载与中文元数据请求，释放浏览器并发连接池；返回时无缝恢复懒加载，且不将主动取消误判为加载失败。

---

## 3. 视觉设计令牌（`web/src/tokens.css`）

`web/src/tokens.css` 是全局字体、色彩、间距、圆角、阴影与层级的唯一事实来源，并由 `tests/unit/design-system.test.mjs` 自动拦截组件样式中的硬编码字面值。

### 排版规范（`14px` 控件字号底线）

拉丁文使用自托管 **Mona Sans**，简体中文使用自托管 **Noto Sans SC Variable**（`--font-synthesis: none`、`font-display: swap`），全部字号基于 `rem`：

| 文本角色 | 字号令牌 | 字重令牌 | 默认值（16px 基准） |
| --- | --- | --- | --- |
| 详情页大标题 | `--text-display` | `--weight-display` | `24px / 700` |
| 页面 / 分区标题 | `--text-heading` | `--weight-heading` | `20px / 600` |
| 次级标题 | `--text-title` | `--weight-title` | `16px / 600` |
| 卡片 / 列表标题 | `--text-body` | `--weight-title` | `14px / 600` |
| 正文 / 输入框内容 | `--text-body` | `--weight-body` | `14px / 400` |
| **所有交互控件**（按钮、紧凑按钮、标签页、下拉菜单与选项） | `--text-control` | `--weight-control` | **`14px / 600`** |
| 字段 / 开关标签 | `--text-meta` / `--text-body` | `--weight-label` | `13px` / `14px`（`500`） |
| 时间戳 / 提示 / 播放器时间 | `--text-caption` | `--weight-caption` | `12px / 400` |
| 状态徽章 | `--text-caption` | `--weight-badge` | `12px / 500` |

- **紧凑按钮（`button.small`）仅缩小内边距与高度（`32px` 对比 `40px`），绝不缩小字号。**
- 在 `<= 680px` 移动端，控件点击热区自动提升至 `44px`，可编辑输入框字号提升至 `16px` 以防 iOS 聚焦放大。
- 悬停或选中状态绝不改变字重、字号或字距。

### 色彩、间距与实色状态徽章

| 维度 | 共享令牌 |
| --- | --- |
| 表面背景 | `--page`、`--surface`、`--surface-soft`、`--surface-raised`、`--surface-selected` |
| 文字层级 | `--ink`、`--ink-secondary`、`--muted`、`--ink-inverse` |
| 强调与语义色 | `--accent`、`--accent-hover`、`--green`、`--orange`、`--red` |
| 状态胶囊 | 统一实色语义底（`--status-ready-bg`、`--status-active-bg`、`--status-warn-bg`、`--status-new-bg`、`--status-neutral-bg`）+ 白色文字（`--ink-inverse`），保持 1–2 个词的简洁标签（如 `新`、`就绪`、`下载中`） |
| 间距与圆角 | `--space-1`..`--space-12`（`2..64px`）、`--radius-small/item/control/panel/dialog`（`4/6/8/12/16px`） |
| 图标尺寸 | `--icon-size`（`18px`）、`--icon-size-control`（`20px`）、`--icon-size-navigation`（`24px`），所有 SVG 子路径起点须在 `24×24` `viewBox` 内 |

---

## 4. 静默降级原则（Calm UI 门禁）

外部 Tracker、公共索引站与社区元数据服务经常波动，界面反馈必须通过**可操作性门禁**：

| 事件类型 | 界面表现 | 可观测渠道 |
| --- | --- | --- |
| **瞬时 / 可自愈事件**（中文简介缺失、后台目录轮询超时、快速切轨触发 `play()` `AbortError`、镜像站点自动熔断切换） | **界面静默**。保留已有缓存或原文，后台退避重试，不打断浏览与播放。 | `console.warn`（`[catalog-metadata]`）+ 服务端 `[playback]` / 健康指标 |
| **用户主动触发的局部失败**（点击 API **测试** 失败、无法访问的 `.torrent` 链接、在线字幕返回 0 条） | 在对应控件旁展示**温和内联提示**与一键 **重试**。 | 服务端请求日志 + `X-Request-ID` |
| **需用户决策的阻塞项**（磁盘不足、同目录入库锁冲突、缺少 FFmpeg 且浏览器无法解码、删除文件） | **明确横幅或二次确认弹窗**，说明通俗解决方案（默认聚焦 `取消`）。 | `/healthz`、`/api/diagnostics` 与服务端错误日志 |

---

## 5. 交互与极简播放器 OSD 约束

- **顶层浮层托管**：自定义下拉菜单（`web/src/ui-controls.ts`）与 Video.js 菜单（`.vjs-menu-content`）使用原生 HTML Popover API（或挂载于活动 `<dialog>` / 全屏 `#video` 节点内），彻底避免被 `overflow: hidden` 或底部导航栏裁切。
- **极简影院 OSD**：
  - 顶栏 `.player-heading-actions` 最多仅保留 **画中画**（桌面视频）与 **关闭**（全屏时自动移入 `#video` 内）。
  - 底栏 `#player-tools` 仅保留 **音轨**、**字幕** 与 **播放设置** 三个图标按钮。
  - 次级操作（**兼容模式播放**、**截图**、**保存原文件**、**快捷键**、上传/在线字幕）统一收纳于右下角有界 `#player-studio` 浮层中。
- **轮询稳定性**：后台状态刷新必须保留键盘焦点、已展开菜单、手动滚动位置与未保存表单草稿，且不重放列表入场动画（尊重 `prefers-reduced-motion`）。

---

## 6. 双语术语契约（`web/src/zh-CN.ts`）

所有用户可见文本必须在 React 渲染或控制器更新阶段通过 `t(...)` 翻译，禁止事后篡改 DOM 文本：

| 概念 | 简体中文（`zh-CN`） | English（`en`） |
| --- | --- | --- |
| 影视发现目录 | `影视发现` | `Movies & TV` |
| 追剧关注 | `追剧关注` | `Watchlist` |
| 聚合种子搜索 | `种子搜索` | `Search torrents` |
| 统一任务与暂存工作区 | `文件与下载` | `Files & downloads` |
| 已整理媒体库 | `媒体库` | `Media library` |
| 规范化入库流程 | `整理并入库` | `Organize & import` |
| 手动元数据绑定 | `匹配影视信息` | `Match metadata` |
| 服务端兜底转码 | `兼容模式播放` | `Compatible playback` |
| 浏览器下载副本 | `保存到设备` | `Save to device` |
