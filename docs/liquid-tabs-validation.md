# Stage 04.2.F.1 — Liquid Glass Tabs 正式接入验收记录

> **基线**：`2f03d77438c3f812e85750dc2eb18c0a6d1c5579`  
> **技术选型**：路线 C（Optical Glass / WebGL2）为默认渲染方案，路线 B（Spring Glass / CSS）为 WebGL2 不可用或上下文丢失时的自动降级方案；共用同一套物理弹簧与交互状态机，未新增任何 npm 依赖，未新增渲染模式设置项。

---

## 一、实际改动清单

| 文件路径 | 改动性质 | 说明 |
| --- | --- | --- |
| `frontend/src/styles/tokens.css` | 修改 | 在 Light / Dark 根变量下新增 6 项 Liquid Tabs 语义色（`--liquid-tab-track-bg`、`--liquid-tab-track-border`、`--liquid-tab-rest-bg`、`--liquid-tab-rest-border`、`--liquid-tab-rest-highlight`、`--liquid-tab-rest-shadow`），遵循色值单一真源约束 |
| `frontend/src/components/common/liquid-tabs/springMotion.ts` | 新增 | 复用并精修解析二阶弹簧物理引擎（`stepAnalyticalSpring` + `SpringLensController`）：起跳快速通透化、体积守恒速度拉伸、轻浮与 260ms 落地高光、快点/中途反向动量继承、静止自动停帧 |
| `frontend/src/components/common/liquid-tabs/opticalRenderer.ts` | 新增 | 升级为 **双纹理单通道 WebGL2 2D 胶囊 SDF 光学渲染器**（`uBg` 背景轨道 + `uLabels` 透明前景文字），全局共享唯一 1 个 WebGL2 上下文并带引用计数生命周期回收与 `webglcontextlost` 降级保护 |
| `frontend/src/components/common/liquid-tabs/useLiquidTabsMotion.ts` | 新增 | 路线 C 与路线 B 共用的 DOM 测量、`ResizeObserver`、`document.fonts.ready`、`MutationObserver(data-theme)`、指针按压/拖拽/越界取消（支持多指隔离与 `lostpointercapture`/`blur` 保护）、`prefers-reduced-motion` 与 `visibilitychange` 停帧逻辑 |
| `frontend/src/components/common/liquid-tabs/LiquidTabs.vue` | 新增 | 可复用通用 Tabs 组件，基于 `reka-ui ^2.11.0`（`TabsRoot` / `TabsList` / `TabsTrigger`）承载选中态、键盘导航与 ARIA 语义；内部整合路线 C（WebGL2 光学飞行玻璃）与路线 B（自动 CSS 弹簧降级） |
| `frontend/src/components/home/SupportedSites.vue` | 修改 | 将原手写分类按钮条替换为 `<LiquidTabs>`，保持现有 24px 胶囊高度、12px 字号、分类逻辑、17 个平台图标与动态「常用」排序不变 |

---

## 二、核心视觉优化：「它跳起来时，是一整块玻璃在飞」

### 2.1 优化前「奶白色外壳包裹玻璃」的 3 处代码根因

通过审计 04-2F-0 原型源码与特写关键帧（`experiments/liquid-tabs/artifacts/travel_stretch_keyframe.png`），确认根因如下：

1. **DOM 静态底层在飞行期未彻底隐藏**：旧原型 `.lt-lens-fallback` 透明度计算为 `1 - opticalOverlayOpacity * 0.85`，飞行峰值仍保留 `0.15` 实体白底与阴影，起跳/落地期间更达 `0.4–0.7`，形成视觉上的“底壳包裹”。
2. **Shader 外缘混入高比例奶白与粗白圈**：旧 Shader 在外倒角（占半径 `62%`）叠加了 `edgeTint`（高达 `56%` 白色混合）以及 `3.15px` 宽的 `rimLine` 纯白圈，在浅色底上形成厚重的奶白色圆环外壳。
3. **单纹理混合 + CSS 过渡态采样拖灰文字**：旧版将文字与轨道画在单张纹理上，白雾混色叠加 CSS `transition: color 0.16s` 中间帧采样，使飞行中的中文标签偏灰且底部出现轻微笔画折返。

### 2.2 本轮实施的针对性改造

1. **彻底移除飞行期实体底层**：`LiquidTabs.vue` 在 WebGL2 激活时，起跳瞬间（`clarity: 0.006 → 0.10`）将 `.liquid-tabs-lens-base` 的 `opacity` **严格降至 `0.00`**（Playwright 实测浅/深色飞行态 `flightBaseMaxOpacity = 0`），避免双层胶囊叠加。
2. **双纹理单通道 SDF 光学着色器（`uBg` + `uLabels`）**：
   - 将轨道底色/边框（`uBg`）与 4 个按钮文字（`uLabels`，直接读取 `--text-main` / `--text-sub` 目标语义字色，不受 CSS color transition 拖灰）拆分为独立纹理。
   - 飞行态（`uClarity → 1`）将玻璃体表面着色降至极低通透值（浅色 `2.5%`、深色 `6.5%`），整块胶囊从中心到外缘均以连续弯月形 SDF 法线真实折射轨道边框与文字，并伴随轻微凸透镜放大。
   - 取消粗白圈，改为约 `1px` 级极细菲涅尔顶沿高光弧 + 浅色下柔和折射暗廓 + 左上角微弱曲面玻璃反光；背景色散严格限制在最外沿弯月带（`0.22px`），前景文字零色散、无彩边、无底边折叠重影。
3. **静止态零开销无缝收敛**：落地回弹与 260ms 边缘微光自然淡出后，`uClarity → 0` 平滑收敛至与 `--liquid-tab-rest-bg` 一致的静止胶囊并交回原生 DOM 渲染，立即停止 `requestAnimationFrame`。

### 2.3 优化前后视觉与录屏证据

- 优化前后飞行中段直接对比：[before_vs_after_flight.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/before_vs_after_flight.png)
- 正式首页浅色 8 帧连续序列（静止 → 起跳 → 飞行 → 过冲 → 回弹 → 静止）：[formal_light_sequence.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/formal_light_sequence.png)
- 正式首页深色 8 帧连续序列：[formal_dark_sequence.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/formal_dark_sequence.png)
- 正式首页浅/深色静止全貌、360px 窄屏与 WebGL2 降级态截图：[home_light_idle.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/home_light_idle.png)、[home_dark_idle.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/home_dark_idle.png)、[home_narrow_360px.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/home_narrow_360px.png)、[home_webgl2_fallback.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/home_webgl2_fallback.png)
- 正式首页实际操作录屏（含常规跳跃、快速连点、拖拽与浅/深色切换）：[formal_home_liquid_tabs.webm](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/formal_home_liquid_tabs.webm)

---

## 三、测试与构建验收结果

### 3.1 前端契约测试、类型检查与桌面打包

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 类型检查与前端构建 | `pnpm run build`（`vue-tsc -b frontend && vite build frontend`） | **通过**（0 报错，2.76s） |
| 前端 9 项既有契约测试 | `test:downloads` / `test:archive` / `test:credentials` / `test:preferences` / `test:creative-logo` / `test:youtube` / `test:runtime` / `test:clipboard` / `test:lifecycle` | **全部通过**（9/9） |
| Windows MyGo 正式打包 | `pnpm run mygo:build` | **通过**（`build/windows-amd64/MFetch.exe` 21.3 MB，`mfetch-setup-1.0.0-amd64.exe` 101.8 MB） |
| `MFetch.exe` 实机启动冒烟 | 启动 `build/windows-amd64/MFetch.exe` 观察 3 秒 | **正常存活**（无启动崩溃，待用户实机交互验收） |

### 3.2 Playwright 正式首页全场景验证（`frontend/dist`）

实测报告：[verify_formal_report.json](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/verify_formal_report.json)

- **控制台与运行时错误**：`consoleErrors = 0`，`pageErrors = 0`。
- **默认渲染模式与底层彻底隐去**：`defaultRenderMode = "webgl2"`，浅色/深色飞行态 `flightBaseMaxOpacity = 0.00`（零双层胶囊）。
- **四分类切换与图标矩阵**：`media (10)` / `books (5)` / `cloud (3)` / `frequent (8)` 全部对齐误差 `0px`、正常回到 `idle`。
- **160ms 慢按点击**：完整运行 `59` 帧物理飞行并精准落位 `cloud`（无跳动画）。
- **快速连点（85ms 间隔）**：连续动量继承，最终落位 `frequent`，对齐误差 `0px`，状态回归 `idle`。
- **飞行中途反向（65ms 折返）**：实测去程速度 `+1078.2 px/s` 平滑减速反转至回程 `-748.1 px/s`，无瞬移。
- **拖拽与越界取消**：水平拖拽触发 `drag` 态并精准落位 `books`；向下拖离 `>42px` 自动取消回弹至原项。
- **键盘导航与无障碍**：`ArrowRight → media`、`End → cloud`、`Home → frequent`，`role="tablist"` / `role="tab"` / `aria-selected` / `role="tabpanel"` 完整有效。
- **静止零空转与零布局偏移**：静止 600ms 内 `idleRafDelta = 0`；外围输入框与图标列表 `layoutShiftPx = 0.0px`。
- **窄屏适配（480px / 360px）**：零横向溢出、单行显示（轨道宽 `210px`）、对齐误差 `0px`。
- **`prefers-reduced-motion: reduce`**：瞬时切换至 `cloud`，`rafDelta = 0`，`state = "idle"`。
- **WebGL2 不可用自动降级**：模拟 `getContext('webgl2') === null` 后自动切换为 `data-render-mode="css-fallback"`（路线 B），正常切换落位 `books`，0 报错。

### 3.3 硬件 GPU vs 软件渲染性能区分实测

| 环境 | 渲染后端 | 渲染模式 | 连续快切平均帧间隔 | P95 帧间隔 | 估算帧率 | 静止 600ms RAF 增长 |
| --- | --- | --- | --- | --- | --- | --- |
| **硬件 GPU（Edge 158，与 Windows WebView2 同源 D3D11 管线）** | `ANGLE (Intel(R) Iris(R) Xe Graphics Direct3D11)` | `webgl2` | `16.66 ms` | **`16.90 ms`** | `60.0 FPS` | `0` |
| **软件渲染（Headless Chromium 156）** | `ANGLE (Vulkan 1.3.0 SwiftShader)` | `webgl2` | `15.36–16.01 ms` | `17.4–17.9 ms` | `60+ FPS` | `0` |

> 硬件 GPU 实测数据源：[gpu_probe_edge.json](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-1/gpu_probe_edge.json)。

---

## 四、已验证边界与遗留待实机确认项

1. **MyGo / WebView2 真实窗口交互目视验收**：本轮已完成 `MFetch.exe` 构建、进程启动冒烟以及同源 Edge D3D11 硬件 GPU 帧率实测；由于自动化脚本未直接驱动原生桌面 WebView2 窗口截图，需由用户在最新 `build/windows-amd64/MFetch.exe` 中亲自点击体验浅/深色、不同 DPI 缩放（100%/125%/150%）及高刷屏下的实时观感。
2. **移动端真机触控**：当前仅在桌面 Chromium `360px/480px` 视口与鼠标指针下验证；未来接入移动端时需在真机触摸屏复核 40px 扩展热区与横向拖拽/页面纵向滚动的冲突手感。
3. **静止态与飞行态切屏微感**：当前 `uClarity` 在 `0.006 → 0.10` 区间完成 DOM 静止胶囊向 WebGL2 飞行玻璃的无缝交接；若用户实机在 120Hz/144Hz 屏幕上觉得起跳瞬间通透化节奏偏快或偏慢，可在 `springMotion.ts` 中微调 `clarityK`（当前起跳 `420` / 落地 `210`）即可，无需改架构。
