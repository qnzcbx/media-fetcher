# Stage 04.2.F.2 — 首页下载卡片弹性菜单动效实现与视觉修正记录

> **参考来源**：`bilalgursen/liquid-glass`（MIT，`glass-popup.tsx` 中 `opening: 'grow'` 与 `MENU` 弹簧模型）。  
> **核心视觉目标**：「**更多按钮自身变形成菜单**」，整个展开、停留与收回过程中仅存在**一个连续的视觉主体**，避免原按钮与菜单并存成两个独立对象。  
> **实施范围**：覆盖首页「我的下载」卡片（`DownloadGallery.vue` → `DownloadCard.vue`）及「我的下载」详细管理页列表项（`DownloadListItem.vue`），未新增 npm 依赖，未改动已完成 Liquid Tabs 视觉效果。

---

## 一、实际改动清单

| 文件路径 | 改动说明 |
| --- | --- |
| `frontend/src/components/common/useElasticPopupMotion.ts` | 复用 `liquid-tabs/springMotion.ts` 的 `stepAnalyticalSpring` 解析二阶弹簧；调整为更自然的弹性节奏（展开 `k=185, c=19.6`，约 400–450ms 自然落定含 ~3.1% 柔和过冲；收回 `k=260, c=28.4`，约 300–350ms 从容收回）；主导方向率先伸展（`lead=1.55, follow=1.35`）；同步驱动单一外壳从原按钮材质（`#202427aa` + `6px` 圆角 + 白色 `···` 图标）平滑变形为菜单卡片（`var(--card-bg)` + `var(--border)` + `10px` 圆角 + 柔化投影），内容保持原始尺寸仅以 `clip-path` 与透明度浮现；收回时内容提前消退（`100ms`），外壳收缩回原按钮并自然恢复 `···` 图标；中途反向继承实时位置与速度 |
| `frontend/src/components/download/DownloadActionMenu.vue` | 取消动画模式下的 `gap = 5` 分离间距：正常向下展开以原按钮**右上角**为固定锚点向左、向下生长；底边缘触发向上翻转时以原按钮**右下角**为固定锚点向左、向上生长；顶层 `popover="manual"` 内部渲染单一变形外壳 `.menu-surface`（含卡片层、按钮暗底层与精确锁位的 `<Ellipsis :size="16" />`）及原尺寸内容层 `.menu-items`；保留原有菜单外观、边缘避让、键盘导航（`ArrowDown/Up/Home/End/Escape`）与关闭期指针穿透 |
| `frontend/src/components/download/DownloadCard.vue` | 将原 `more--anchored` 修正为 `more--taken`：菜单接管视觉表现期间仅隐藏原按钮视觉外观（`opacity: 0; transition: none`，**不使用 `display: none`**，完整保留 DOM 尺寸测量与键盘焦点）；收回完毕后通过 1 帧 `more--restoring` 无缝交还给真实 `.more` 按钮并在鼠标离卡时柔和淡出 |
| `frontend/src/components/download/DownloadGallery.vue` | 为首页「我的下载」卡片启用 `elasticMenu` |
| `frontend/src/components/download/DownloadListItem.vue` | 为「我的下载」详细管理页列表项接入同一套按钮本体变形菜单（`animated` + `anchor-variant="row"`，精确匹配 `34×34` 行按钮 `var(--border)` 底色与 `18px` 三点图标，打开/收回期以 `.more-btn--taken` 隐藏原按钮外观并保留 DOM 锚点） |

---

## 二、Playwright 视觉修正后全场景验收结果

验证脚本：[verify_elastic_menu.py](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/verify_elastic_menu.py) · 实测数据：[verify_elastic_menu.json](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/verify_elastic_menu.json)

- **控制台与运行时报错**：`0` 错误。
- **单一连续视觉主体**：浅/深色展开与收回全周期内，原 `.more` 按钮视觉均保持隐藏（`singleSubjectMoreHiddenOpen: true`、`singleSubjectMoreHiddenClosing: true`），同时保留 `22×22` DOM 几何框（`anchorDomKept: true`）；收回至 `p = 0.05` 时外壳已平滑变回 `#202427aa` 暗底并恢复白色 `···`，全程无双按钮、无闪烁断层。
- **零间隙共角锚定生长**：向下展开右上角精确锁定（`cornerPinnedDown: true`）；窗口底边向上翻转时右下角精确锁定（`menuRect.b === anchorRect.b === 378.30`，`menuRect.r === anchorRect.r === 794`），四边留足边距无裁切。
- **主导轴伸展、自然弹性过冲与零文字变形**：`earlyVerticalLead: true`，过冲峰值 `p = 1.029–1.031`；菜单项高度全程稳定 `34.00px`（`textHeightStable: true`）。
- **中途反向连续无瞬移**：展开至 `0.583` 按 `Escape` 收回至 `0.277`，收回中途点击原按钮位置平滑反向重开至 `0.562` 并最终落定 `open`（`continuous: true`）。
- **跨卡片切换、键盘导航、外部关闭与停帧**：跨卡切换活跃 `role="group"` 恒为 `1`；`ArrowDown → 打开文件`、`End → 删除`、`Escape` 与外部点击均正常收回卸载；静止 500ms `0` RAF 空转；`prefers-reduced-motion` `0` RAF 瞬时开关；首页 Liquid Tabs 维持 `webgl2` 零回归。

### 关键帧与操作录屏证据
- 浅色模式按钮变形展开 → 过冲回弹 → 收回恢复三点 8 帧接触表：[menu_light_sequence.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/menu_light_sequence.png)
- 深色模式按钮变形展开 → 过冲回弹 → 收回恢复三点 8 帧接触表：[menu_dark_sequence.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/menu_dark_sequence.png)
- 右下边缘向上翻转共角避让实拍：[menu_edge_avoidance.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/menu_edge_avoidance.png)
- 最新实操录屏：[elastic_menu_demo.webm](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/elastic_menu_demo.webm)
- 「我的下载」详细管理页列表项浅/深色变形验证：[downloads_list_menu_sequence.png](file:///C:/Code_Home/2_projects/media-fetcher/experiments/liquid-tabs/artifacts-04-2f-2/downloads_list_menu_sequence.png)（浅/深色均通过 `btnHidden: true`、`btnKept: true`、`cornerPinned: true`、`closedCleanly: true` 与跨行互斥 `activeGroupsOnSwitch: 1`）

---

## 三、构建与前端契约测试

- `pnpm run build`（`vue-tsc -b frontend && vite build frontend`）：**通过**（0 报错）。
- 前端 9 项契约回归测试：**9/9 全部通过**。
- `pnpm run mygo:build`：产出最新 `build/windows-amd64/MFetch.exe` 供实机验收。
