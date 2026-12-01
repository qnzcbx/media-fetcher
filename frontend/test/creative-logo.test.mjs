import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(__dirname, "..");
const repoRoot = path.resolve(frontendRoot, "..");

const vite = await createServer({ root: "frontend", server: { middlewareMode: true, ws: false } });
try {
  const pkg = await vite.ssrLoadModule("@mfetch/creative-logo");
  const logoUtils = await vite.ssrLoadModule("/src/utils/creativeLogo.ts");

  // 1. 正式包导出与全部作品元数据核对（动态扩展，不硬编码作品数量）
  const totalArtworks = pkg.ARTWORK_CATALOG.length;
  assert.equal(totalArtworks, 9);
  assert.deepEqual(pkg.ARTWORK_IDS, logoUtils.CREATIVE_LOGO_IDS);
  assert.ok(pkg.ARTWORK_IDS.includes("darkroom-print"));
  assert.ok(pkg.ARTWORK_IDS.includes("origami-courier"));
  for (const id of logoUtils.CREATIVE_LOGO_IDS) {
    assert.equal(pkg.isValidArtworkId(id), true);
    const instance = pkg.createArtworkById(id);
    assert.equal(instance.id, id);
    assert.equal(typeof instance.mount, "function");
    assert.equal(typeof instance.play, "function");
    assert.equal(typeof instance.pause, "function");
    assert.equal(typeof instance.replay, "function");
    assert.equal(typeof instance.triggerInteraction, "function");
    assert.equal(typeof instance.setTheme, "function");
    assert.equal(typeof instance.setSize, "function");
    assert.equal(typeof instance.setSpeed, "function");
    assert.equal(typeof instance.setQuiet, "function");
    assert.equal(typeof instance.setReducedMotion, "function");
    assert.equal(typeof instance.renderAt, "function");
    assert.equal(typeof instance.destroy, "function");
    instance.destroy();
  }
  assert.equal(pkg.isValidArtworkId("unknown-id"), false);

  // 2. 每日轮换：同一本地自然日不同时间点完全稳定；连续 N 天覆盖全部 N 件作品且按 N 日周期循环
  const morning = new Date(2026, 10, 29, 0, 5, 0);
  const afternoon = new Date(2026, 10, 29, 14, 30, 0);
  const night = new Date(2026, 10, 29, 23, 59, 59);
  assert.equal(logoUtils.getLocalDateKey(morning), "2026-11-29");
  assert.equal(logoUtils.pickDailyArtworkId(morning), logoUtils.pickDailyArtworkId(afternoon));
  assert.equal(logoUtils.pickDailyArtworkId(morning), logoUtils.pickDailyArtworkId(night));

  const seenCycleDays = new Set();
  const baseDay = new Date(2026, 10, 29, 12, 0, 0);
  for (let offset = 0; offset < totalArtworks; offset++) {
    const d = new Date(baseDay.getFullYear(), baseDay.getMonth(), baseDay.getDate() + offset, 12, 0, 0);
    seenCycleDays.add(logoUtils.pickDailyArtworkId(d));
  }
  assert.equal(seenCycleDays.size, totalArtworks, "N consecutive local days must visit all artworks");
  const nextCycleStart = new Date(baseDay.getFullYear(), baseDay.getMonth(), baseDay.getDate() + totalArtworks, 12, 0, 0);
  assert.equal(logoUtils.pickDailyArtworkId(nextCycleStart), logoUtils.pickDailyArtworkId(baseDay));

  // 3. 跨日更新验证
  const nextDay = new Date(2026, 10, 30, 0, 1, 0);
  assert.notEqual(logoUtils.pickDailyArtworkId(baseDay), logoUtils.pickDailyArtworkId(nextDay));

  // 4. 每次启动随机边界与确定性验证
  assert.equal(logoUtils.pickRandomArtworkId(() => 0), logoUtils.CREATIVE_LOGO_IDS[0]);
  assert.equal(logoUtils.pickRandomArtworkId(() => 0.9999), logoUtils.CREATIVE_LOGO_IDS[totalArtworks - 1]);
  assert.equal(logoUtils.pickRandomArtworkId(() => Number.NaN), logoUtils.CREATIVE_LOGO_IDS[0]);

  // 5. 四种展示模式解析及异常 ID 安全回退
  const dailyRes = logoUtils.resolveCreativeLogo({
    mode: "daily",
    fixedArtwork: "handwriting",
    sessionRandomArtwork: "split-flap",
    date: morning,
  });
  assert.equal(dailyRes.kind, "artwork");
  assert.equal(dailyRes.artworkId, logoUtils.pickDailyArtworkId(morning));

  const randomRes = logoUtils.resolveCreativeLogo({
    mode: "random",
    fixedArtwork: "handwriting",
    sessionRandomArtwork: "split-flap",
    date: morning,
  });
  assert.equal(randomRes.kind, "artwork");
  assert.equal(randomRes.artworkId, "split-flap");

  const fixedRes = logoUtils.resolveCreativeLogo({
    mode: "fixed",
    fixedArtwork: "botanical-logo",
    sessionRandomArtwork: "split-flap",
    date: morning,
  });
  assert.equal(fixedRes.kind, "artwork");
  assert.equal(fixedRes.artworkId, "botanical-logo");

  const corruptFixedRes = logoUtils.resolveCreativeLogo({
    mode: "fixed",
    fixedArtwork: "deleted-future-artwork",
    sessionRandomArtwork: "split-flap",
    date: morning,
  });
  assert.equal(corruptFixedRes.kind, "artwork");
  assert.equal(corruptFixedRes.artworkId, logoUtils.DEFAULT_CREATIVE_LOGO_ARTWORK);

  const staticRes = logoUtils.resolveCreativeLogo({
    mode: "static",
    fixedArtwork: "botanical-logo",
    sessionRandomArtwork: "split-flap",
    date: morning,
  });
  assert.equal(staticRes.kind, "static");
  assert.equal(staticRes.artworkId, null);

  // 6. 自动入场重播 10 秒冷却门控确定性测试
  const gate = logoUtils.createAutoReplayGate(10_000);
  assert.equal(gate.canTrigger(1_000), true);
  assert.equal(gate.tryConsume(1_000), true);
  assert.equal(gate.canTrigger(5_000), false);
  assert.equal(gate.tryConsume(9_999), false);
  assert.equal(gate.canTrigger(11_000), true);
  assert.equal(gate.tryConsume(11_000), true);
  // 用户手动切换后 reset 应立即放行
  gate.reset();
  assert.equal(gate.tryConsume(11_100), true);

  // 7. 源码与 Workspace 依赖边界契约验证：使用 workspace:*，不依赖 experiments，不含实验室字样，支持静态降级
  const rootPkg = JSON.parse(readFileSync(path.join(repoRoot, "package.json"), "utf8"));
  assert.equal(rootPkg.dependencies["@mfetch/creative-logo"], "workspace:*");
  assert.ok(!JSON.stringify(rootPkg).includes("experiments"), "package.json must not reference experiments/");
  assert.ok(!JSON.stringify(rootPkg).includes("vendor/mfetch-creative-logo"), "package.json must not reference legacy vendor tgz");

  const workspaceYaml = readFileSync(path.join(repoRoot, "pnpm-workspace.yaml"), "utf8");
  assert.match(workspaceYaml, /packages\/\*/);
  assert.doesNotMatch(workspaceYaml, /experiments/);

  const hostSrc = readFileSync(path.join(frontendRoot, "src/components/home/HomeCreativeLogo.vue"), "utf8");
  assert.match(hostSrc, /BrandWordmark/);
  assert.doesNotMatch(hostSrc, /Creative Logo Lab/);
  assert.doesNotMatch(hostSrc, /experiments\//);

  const modeLabels = logoUtils.CREATIVE_LOGO_MODES.map((m) => m.label);
  assert.deepEqual(modeLabels, ["每日轮换", "每次启动随机", "固定作品", "静态字标"]);

  const settingsSrc = readFileSync(path.join(frontendRoot, "src/components/settings/SettingsDrawer.vue"), "utf8");
  assert.match(settingsSrc, /首页字标/);
  assert.match(settingsSrc, /CREATIVE_LOGO_MODES/);
  assert.match(settingsSrc, /CREATIVE_LOGO_OPTIONS/);
  assert.doesNotMatch(settingsSrc, /Creative Logo Lab/);

  console.log("创意字标策略、冷却门控与正式集成契约测试通过");
} finally {
  await vite.close();
}
