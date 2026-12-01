// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import {
  ARTWORK_CATALOG,
  DEFAULT_BRAND,
  MECHANICAL_CONFIG,
  SPLIT_FLAP_LAYOUT,
  buildGearOutlinePath,
  buildSignalWordmarkSkeleton,
  buildSplitFlapSchedules,
  buildOrigamiWordLayout,
  compileBotanicalModel,
  computeGearCenterDistance,
  computeLogoAnchors,
  computeMeshedGearAngle,
  computeSplitFlapSlots,
  createArtworkLifecycle,
  createBotanicalLogoArtwork,
  createDarkroomPrintArtwork,
  createFilmProjectorArtwork,
  createHandwritingArtwork,
  createMechanicalLogoArtwork,
  createOrigamiCourierArtwork,
  createSignalCaptureArtwork,
  createSplitFlapArtwork,
  evaluateOrigamiLetterAt,
  evaluateSplitFlapModule,
  sampleOrigamiFlight,
  solveHorizontalSliderCrank,
  solveMechanicalKinematics,
  solveVerticalSliderCrank,
  svgEl,
} from "../src";

describe("核心几何、齿轮啮合与解析曲柄滑块数学", () => {
  it("同模数齿轮分度圆与外啮合中心距严格相等，且相邻齿轮反向传动比精确", () => {
    const mod = 2.45;
    const g1 = buildGearOutlinePath(16, mod);
    const g2 = buildGearOutlinePath(12, mod);
    const g3 = buildGearOutlinePath(10, mod);

    expect(g1.pitchRadius).toBeCloseTo(19.6, 6);
    expect(g2.pitchRadius).toBeCloseTo(14.7, 6);
    expect(g3.pitchRadius).toBeCloseTo(12.25, 6);
    expect(computeGearCenterDistance(16, 12, mod)).toBeCloseTo(g1.pitchRadius + g2.pitchRadius, 6);
    expect(computeGearCenterDistance(12, 10, mod)).toBeCloseTo(g2.pitchRadius + g3.pitchRadius, 6);

    // 验证传动比与反向旋转关系：Δθ2 / Δθ1 = -z1 / z2
    const alpha = 0.28;
    const a0 = computeMeshedGearAngle(0, 16, 12, alpha);
    const a1 = computeMeshedGearAngle(1.0, 16, 12, alpha);
    expect(a1 - a0).toBeCloseTo(-16 / 12, 6);
  });

  it("水平与竖直解析曲柄滑块在整个 360° 周期内连杆长度绝对恒定、滑块严格留在轴线上", () => {
    const rodLen = 96;
    const crankR = 11;
    const center = { x: 200, y: 120 };

    for (let deg = 0; deg < 360; deg += 5) {
      const rad = (deg * Math.PI) / 180;
      const hSol = solveHorizontalSliderCrank(center, crankR, rad, rodLen, center.y, 1);
      expect(hSol.sliderPin.y).toBeCloseTo(center.y, 6);
      expect(hSol.rodLength).toBeCloseTo(rodLen, 6);

      const vSol = solveVerticalSliderCrank(center, crankR, rad, rodLen, center.x, -1);
      expect(vSol.sliderPin.x).toBeCloseTo(center.x, 6);
      expect(vSol.rodLength).toBeCloseTo(rodLen, 6);
    }
  });

  it("Logo Anchors 可在替换品牌名称后正确重新计算字标边界与锚点", () => {
    const aDefault = computeLogoAnchors(DEFAULT_BRAND);
    const aCustom = computeLogoAnchors({ ...DEFAULT_BRAND, name: "MFetch" });
    expect(aDefault.name).toBe("Media Fetcher");
    expect(aCustom.name).toBe("MFetch");
    expect(aCustom.box.width).toBeLessThan(aDefault.box.width);
    expect(aCustom.seat.x).toBeGreaterThan(aCustom.box.x);
    expect(aCustom.seat.x).toBeLessThan(aCustom.box.right);
  });

  it("Stage B 机械字标全周期运动学：齿轮中心距、啮合比、双连杆刚性长度、滑块/活塞行程安全边界与同步带线速度全校验", () => {
    const cfg = MECHANICAL_CONFIG;
    const g1 = buildGearOutlinePath(cfg.z1, cfg.module);
    const g2 = buildGearOutlinePath(cfg.z2, cfg.module);
    const g3 = buildGearOutlinePath(cfg.z3, cfg.module);
    const g4 = buildGearOutlinePath(cfg.z4, cfg.module);

    // 1. 外啮合中心距严格等于分度圆半径之和
    const d12 = Math.hypot(cfg.g2Pos.x - cfg.g1Pos.x, cfg.g2Pos.y - cfg.g1Pos.y);
    const d34 = Math.hypot(cfg.g4Pos.x - cfg.g3Pos.x, cfg.g4Pos.y - cfg.g3Pos.y);
    expect(d12).toBeCloseTo(g1.pitchRadius + g2.pitchRadius, 6);
    expect(d34).toBeCloseTo(g3.pitchRadius + g4.pitchRadius, 6);

    // 2. 齿轮外径严格留出横梁底面与画布底边安全间隙
    const girderBottom = cfg.girderY + cfg.girderHeight;
    expect(cfg.drivetrainY - g1.outerRadius).toBeGreaterThan(girderBottom + 6);
    expect(cfg.drivetrainY + g1.outerRadius).toBeLessThan(cfg.viewBox.height - 10);

    // 3. 字母 I 活塞轴线与 G2 同轴，字母 C 与 G3 中心垂直对齐
    expect(cfg.g2Pos.x).toBeCloseTo(cfg.iRailX, 6);
    expect(cfg.g3Pos.x).toBeCloseTo(cfg.cCenter.x, 6);

    // 4. 全 360°（72 个采样相位）验证传动比、连杆长度恒定、无穿模脱节与同步带速度匹配
    const k0 = solveMechanicalKinematics(0);
    for (let i = 0; i < 72; i++) {
      const theta1 = (i * Math.PI * 2) / 72;
      const k = solveMechanicalKinematics(theta1);

      // 反向啮合传动比 & 同步带 1:1 同步
      expect(k.theta2 - k0.theta2).toBeCloseTo(-theta1 * (cfg.z1 / cfg.z2), 6);
      expect(k.theta3).toBeCloseTo(theta1, 6);
      expect(k.theta4 - k0.theta4).toBeCloseTo(-theta1 * (cfg.z3 / cfg.z4), 6);

      // 水平与竖直曲柄销为同一个点
      expect(k.horizontal.crankPin.x).toBeCloseTo(k.vertical.crankPin.x, 6);
      expect(k.horizontal.crankPin.y).toBeCloseTo(k.vertical.crankPin.y, 6);

      // 水平连杆刚性恒定，滑块严格处于滑槽内腔边界内
      expect(k.horizontal.rodLength).toBeCloseTo(cfg.rodLengthH, 6);
      expect(k.horizontal.sliderPin.y).toBeCloseTo(cfg.drivetrainY, 6);
      expect(k.horizontal.sliderPin.x - cfg.horizontalSlotBounds.blockHalfWidth).toBeGreaterThan(
        cfg.horizontalSlotBounds.minX,
      );
      expect(k.horizontal.sliderPin.x + cfg.horizontalSlotBounds.blockHalfWidth).toBeLessThan(
        cfg.horizontalSlotBounds.maxX,
      );

      // 竖直连杆刚性恒定，十字头始终保持在横梁底面以下，无斜穿横梁
      expect(k.vertical.rodLength).toBeCloseTo(cfg.rodLengthV, 6);
      expect(k.vertical.sliderPin.x).toBeCloseTo(cfg.iRailX, 6);
      expect(k.vertical.sliderPin.y).toBeGreaterThan(girderBottom + 2);

      // 字母 I 活塞头严格 1:1 刚性随动且始终停留在缸筒视窗内部，顶部柱塞盖不撞入上端盖且不越出画布顶部
      expect(k.vertical.sliderPin.y - k.pistonHeadY).toBeCloseTo(cfg.pistonHeadOffset, 6);
      expect(k.vertical.sliderPin.y - k.pistonCapBottomY).toBeCloseTo(cfg.pistonCapOffset, 6);
      expect(k.pistonHeadY - cfg.pistonWindowBounds.headHalfHeight).toBeGreaterThan(
        cfg.pistonWindowBounds.topY,
      );
      expect(k.pistonHeadY + cfg.pistonWindowBounds.headHalfHeight).toBeLessThan(
        cfg.pistonWindowBounds.bottomY,
      );
      expect(k.pistonCapBottomY).toBeGreaterThan(36);
      expect(k.pistonCapBottomY).toBeLessThan(59.6);

      // 同步带线位移严格等于 theta1 * beltPulleyRadius
      expect(k.beltLinearDisplacement).toBeCloseTo(theta1 * cfg.beltPulleyRadius, 6);
    }
  });
});

describe("四件作品生命周期隔离、确定性 renderAt 与销毁防泄漏", () => {
  it("每个作品均可独立挂载、切换主题/尺寸/速度/调试/安静模式、确定性 renderAt 并干净销毁（零残留 RAF/监听）", () => {
    let nextRafId = 1;
    const activeRafs = new Set<number>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation(() => {
      const id = nextRafId++;
      activeRafs.add(id);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });
    const docAddSpy = vi.spyOn(document, "addEventListener");
    const docRemoveSpy = vi.spyOn(document, "removeEventListener");

    try {
      for (const item of ARTWORK_CATALOG) {
        const host = document.createElement("div");
        document.body.append(host);

        const art = item.factory();
        art.mount(host, { theme: "light", width: 600, autoplay: true });
        expect(host.querySelector("svg")).not.toBeNull();
        expect(activeRafs.size).toBe(1);

        art.pause();
        expect(activeRafs.size).toBe(0);

        art.play();
        expect(activeRafs.size).toBe(1);

        art.setTheme("dark");
        art.setSize(420);
        art.setSpeed(1.5);
        art.setLoop(false);
        art.setDebug(true);
        art.setQuiet(true);
        expect(activeRafs.size).toBe(0);
        expect(art.getState().phase).toBe("idle");
        // 安静模式下抑制交互
        art.triggerInteraction();
        expect(activeRafs.size).toBe(0);
        art.setQuiet(false);
        art.setReducedMotion(false);
        art.triggerInteraction();
        art.renderAt(1.2, { phase: "idle", totalTime: 2.0, theme: "light", debug: false });
        expect(activeRafs.size).toBe(0);
        expect(art.getState().theme).toBe("light");
        expect(art.getState().phase).toBe("idle");

        art.setBrand({ name: "MFetch" });
        expect(art.getState().brand.name).toBe("MFetch");

        art.destroy();
        expect(activeRafs.size).toBe(0);
        expect(host.innerHTML).toBe("");
        host.remove();
      }

      // 验证每次注册的 visibilitychange 监听在 destroy 时都已成对移除
      const visAdds = docAddSpy.mock.calls.filter(([ev]) => ev === "visibilitychange").length;
      const visRemoves = docRemoveSpy.mock.calls.filter(([ev]) => ev === "visibilitychange").length;
      expect(visRemoves).toBe(visAdds);
      expect(visAdds).toBeGreaterThanOrEqual(ARTWORK_CATALOG.length);
    } finally {
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
      docAddSpy.mockRestore();
      docRemoveSpy.mockRestore();
    }
  });

  it("Handwriting 默认仅完整书写一次，写完后真正停止 RAF 与冗余 DOM 更新，切主题/尺寸不重播，点击/replay/实验循环均按策略工作", () => {
    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });

    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) {
        cb(nowMs);
      }
    };

    const host = document.createElement("div");
    document.body.append(host);

    try {
      const hw = createHandwritingArtwork();
      expect(hw.policy.idleMode).toBe("static-after-entrance");
      expect(hw.policy.defaultLoop).toBe(false);

      // 默认挂载：loop 应为 false，处于 entrance 且启动 RAF
      hw.mount(host, { theme: "light", width: 600, autoplay: true });
      expect(hw.getState().loop).toBe(false);
      expect(hw.getState().phase).toBe("entrance");
      expect(hw.getState().rafActive).toBe(true);
      expect(activeRafs.size).toBe(1);

      // 推进时间超过 4.4s 书写时长（每步 50ms，共 96 步 = 4.8s）
      let now = 1000;
      flushFrame(now);
      for (let i = 0; i < 96; i++) {
        now += 50;
        flushFrame(now);
      }

      // 写完后进入 idle 静止态，RAF 彻底停止，字标完整且钢笔隐藏
      expect(hw.getState().phase).toBe("idle");
      expect(hw.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);
      const maskRect = host.querySelector("mask rect");
      const penGroup = host.querySelector(".fountain-pen");
      expect(maskRect?.getAttribute("opacity")).toBe("1");
      expect(penGroup?.getAttribute("opacity")).toBe("0");

      // 切换主题、尺寸、速度、安静模式、调试开关：绝不无故重新书写，也不重启 RAF
      const rafCallsBefore = rafSpy.mock.calls.length;
      hw.setTheme("dark");
      hw.setSize(420);
      hw.setSpeed(1.5);
      hw.setQuiet(true);
      hw.setQuiet(false);
      hw.setSpeed(1);
      hw.setDebug(true);
      hw.setDebug(false);
      expect(hw.getState().phase).toBe("idle");
      expect(hw.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);
      expect(rafSpy.mock.calls.length).toBe(rafCallsBefore);

      // 挂起再恢复（默认 resumePolicy: continue）：已完成书写时仍保持静止、不重播、0 RAF
      hw.suspend();
      expect(hw.getState().suspended).toBe(true);
      hw.resume();
      expect(hw.getState().suspended).toBe(false);
      expect(hw.getState().phase).toBe("idle");
      expect(hw.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 点击字标触发重新书写
      const svg = host.querySelector("svg");
      svg?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(hw.getState().phase).toBe("entrance");
      expect(hw.getState().rafActive).toBe(true);
      expect(activeRafs.size).toBe(1);

      // 再次写完后自动停 RAF
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 100; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(hw.getState().phase).toBe("idle");
      expect(hw.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 主动调用 replay() 重新书写
      hw.replay();
      expect(hw.getState().phase).toBe("entrance");
      expect(hw.getState().rafActive).toBe(true);

      // 写完后再验证实验控制面板的主动循环测试能力（setLoop(true)）
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 100; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(hw.getState().phase).toBe("idle");
      expect(activeRafs.size).toBe(0);

      hw.setLoop(true);
      expect(hw.getState().phase).toBe("entrance");
      expect(hw.getState().rafActive).toBe(true);
      // 跑过书写 4.4s + 停顿 2.4s 后仍保持循环运行（不会停止 RAF）
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 160; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(hw.getState().phase).toBe("entrance");
      expect(hw.getState().rafActive).toBe(true);
      expect(activeRafs.size).toBe(1);

      // 关闭实验循环并跑完当前轮后恢复静止停 RAF
      hw.setLoop(false);
      for (let i = 0; i < 120; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(hw.getState().phase).toBe("idle");
      expect(hw.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      hw.destroy();
    } finally {
      host.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it("所有作品 Suspended 时真正停止 RAF，宿主 enter/leave/resume 接口按作品自身策略恢复（含 continue 与 replay-entrance）", () => {
    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });

    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) {
        cb(nowMs);
      }
    };

    const host = document.createElement("div");
    document.body.append(host);

    try {
      // 1. 持续运动作品（如 Mechanical Logo）：入场后保持静息运动，leave/suspend 停 RAF，resume 继续运动
      const mech = createMechanicalLogoArtwork();
      expect(mech.policy.idleMode).toBe("continuous");
      mech.mount(host, { theme: "light", width: 600, autoplay: true });
      let now = 2000;
      flushFrame(now);
      for (let i = 0; i < 60; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(mech.getState().phase).toBe("idle");
      expect(mech.getState().rafActive).toBe(true);
      expect(activeRafs.size).toBe(1);

      // 宿主离场 -> Suspended -> 彻底停止 RAF
      mech.leave();
      expect(mech.getState().suspended).toBe(true);
      expect(mech.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 默认 resume（continue）-> 恢复静息运动，不重置为 entrance
      mech.resume();
      expect(mech.getState().suspended).toBe(false);
      expect(mech.getState().phase).toBe("idle");
      expect(mech.getState().rafActive).toBe(true);
      expect(activeRafs.size).toBe(1);

      // 宿主显式要求窗口恢复时重播入场
      mech.suspend();
      expect(activeRafs.size).toBe(0);
      mech.resume({ replayEntrance: true });
      expect(mech.getState().phase).toBe("entrance");
      expect(mech.getState().rafActive).toBe(true);
      mech.destroy();

      // 2. 验证作品级 resumePolicy: "replay-entrance" 策略
      const replayOnResumeArt = createArtworkLifecycle({
        id: "film-projector",
        title: "Replay Test",
        subtitle: "策略测试",
        description: "验证 resumePolicy = replay-entrance",
        policy: { idleMode: "continuous", defaultLoop: true, resumePolicy: "replay-entrance" },
        entranceDuration: 0.2,
        build(container) {
          const svg = svgEl("svg", { viewBox: "0 0 600 200" });
          container.append(svg);
          return { svg, render() {} };
        },
      });
      replayOnResumeArt.mount(host, { autoplay: true });
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 10; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(replayOnResumeArt.getState().phase).toBe("idle");

      replayOnResumeArt.suspend();
      expect(activeRafs.size).toBe(0);
      replayOnResumeArt.resume();
      expect(replayOnResumeArt.getState().phase).toBe("entrance");
      expect(replayOnResumeArt.getState().rafActive).toBe(true);

      // 宿主显式 enter() 接口
      replayOnResumeArt.leave();
      expect(activeRafs.size).toBe(0);
      replayOnResumeArt.enter();
      expect(replayOnResumeArt.getState().suspended).toBe(false);
      expect(replayOnResumeArt.getState().phase).toBe("entrance");
      expect(replayOnResumeArt.getState().rafActive).toBe(true);

      replayOnResumeArt.destroy();
      expect(activeRafs.size).toBe(0);
    } finally {
      host.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it("05 Botanical Logo 植物拓扑依赖、双种子时序、零悬空叶片与单次生长停帧策略全校验", () => {
    const model = compileBotanicalModel();
    expect(ARTWORK_CATALOG.length).toBe(9);
    expect(model.seeds.length).toBe(2);
    expect(model.branches.length).toBeGreaterThanOrEqual(24);
    expect(model.leaves.length).toBeGreaterThanOrEqual(18);
    expect(model.blossoms.length).toBe(3);

    const branchMap = new Map(model.branches.map((b) => [b.id, b]));

    // 1. 严格校验每个子枝条起点与父枝锚点 0px 贴合，且启动时刻不早于父枝抵达锚点时刻
    for (const b of model.branches) {
      expect(b.path.totalLength).toBeGreaterThan(2);
      // 全部采样点保持在 600x200 安全视窗内
      for (const s of b.path.samples) {
        expect(s.x).toBeGreaterThan(10);
        expect(s.x).toBeLessThan(590);
        expect(s.y).toBeGreaterThan(15);
        expect(s.y).toBeLessThan(190);
      }
      if (b.parentId) {
        const parent = branchMap.get(b.parentId)!;
        expect(parent).toBeDefined();
        const anchor = parent.path.sampleAt(b.parentAnchorU);
        expect(Math.hypot(b.path.startPoint.x - anchor.x, b.path.startPoint.y - anchor.y)).toBeLessThan(0.05);
        expect(b.startTime).toBeGreaterThanOrEqual(parent.startTime);
      }
    }

    // 2. 严格校验每片叶片与花苞锚点落于对应枝条上，且绝不提前悬空出现
    for (const l of model.leaves) {
      const parent = branchMap.get(l.branchId)!;
      const anchor = parent.path.sampleAt(l.anchorU);
      expect(Math.hypot(l.anchorPoint.x - anchor.x, l.anchorPoint.y - anchor.y)).toBeLessThan(0.05);
      expect(l.startTime).toBeGreaterThanOrEqual(parent.startTime);
    }
    for (const bl of model.blossoms) {
      const parent = branchMap.get(bl.branchId)!;
      const anchor = parent.path.sampleAt(bl.anchorU);
      expect(Math.hypot(bl.anchorPoint.x - anchor.x, bl.anchorPoint.y - anchor.y)).toBeLessThan(0.05);
      expect(bl.startTime).toBeGreaterThanOrEqual(parent.startTime);
    }

    // 3. 验证第二颗种子通过轻盈自然接力节奏晚于 Media 唤醒，且不存在横贯两词的硬连接根线
    const seed1 = model.seeds[0]!;
    const seed2 = model.seeds[1]!;
    expect(seed2.startTime).toBeGreaterThan(model.relay.startTime);
    expect(seed2.pos.x).toBeGreaterThan(seed1.pos.x + 180);
    for (const b of model.branches) {
      if (b.role === "root") {
        // 每条根须都局部归属各自种子附近，不跨词拉出横向长线
        const xs = b.path.samples.map((s) => s.x);
        const spanX = Math.max(...xs) - Math.min(...xs);
        expect(spanX).toBeLessThan(60);
      }
    }

    // 4. 验证与 Handwriting 共享的单次生长停帧策略（写完停 RAF、切主题/尺寸不重播、点击重播、挂起停帧）
    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });
    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) cb(nowMs);
    };

    const host = document.createElement("div");
    document.body.append(host);
    try {
      const bot = createBotanicalLogoArtwork();
      expect(bot.policy.idleMode).toBe("static-after-entrance");
      expect(bot.policy.defaultLoop).toBe(false);

      bot.mount(host, { theme: "light", width: 600, autoplay: true });
      expect(bot.getState().loop).toBe(false);
      expect(bot.getState().phase).toBe("entrance");
      expect(bot.getState().rafActive).toBe(true);

      // 推进超过总生长时长
      let now = 1000;
      flushFrame(now);
      const steps = Math.ceil((model.totalDuration + 0.5) / 0.05);
      for (let i = 0; i < steps; i++) {
        now += 50;
        flushFrame(now);
      }

      // 生长完成后静止停帧（0 RAF）
      expect(bot.getState().phase).toBe("idle");
      expect(bot.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 切主题与尺寸不触发重播
      const rafCalls = rafSpy.mock.calls.length;
      bot.setTheme("dark");
      bot.setSize(420);
      expect(bot.getState().phase).toBe("idle");
      expect(bot.getState().rafActive).toBe(false);
      expect(rafSpy.mock.calls.length).toBe(rafCalls);

      // 点击触发从头生长，leave 挂起立刻停 RAF
      host.querySelector("svg")?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(bot.getState().phase).toBe("entrance");
      expect(bot.getState().rafActive).toBe(true);
      bot.leave();
      expect(bot.getState().suspended).toBe(true);
      expect(bot.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 确定性 renderAt 可重复生成同一时刻画面
      bot.renderAt(2.2, { phase: "entrance", theme: "light" });
      const snap1 = host.innerHTML;
      bot.renderAt(2.2, { phase: "entrance", theme: "light" });
      expect(host.innerHTML).toBe(snap1);

      bot.destroy();
      expect(activeRafs.size).toBe(0);
    } finally {
      host.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it("06 Split-Flap 12 模块几何、0°->180° 真实翻片投影、多实例 clipPath 隔离与单次停帧策略校验", () => {
    const slots = computeSplitFlapSlots(
      SPLIT_FLAP_LAYOUT.defaultLetters,
      SPLIT_FLAP_LAYOUT.wordBreakIndex,
    );
    expect(slots.length).toBe(12);
    // 校验词间距大于字母间距，且整体居中于 600px 画布
    const intraGap = slots[1]!.x - (slots[0]!.x + slots[0]!.width);
    const wordGap = slots[5]!.x - (slots[4]!.x + slots[4]!.width);
    expect(wordGap).toBeGreaterThan(intraGap * 3);
    const leftMargin = slots[0]!.x;
    const rightMargin = 600 - (slots[11]!.x + slots[11]!.width);
    expect(leftMargin).toBeCloseTo(rightMargin, 4);

    // 校验翻片物理三阶段：前半程显示旧字符上半片 -> 90° 侧边厚度显现 -> 后半程显示新字符下半片
    const plan = buildSplitFlapSchedules(SPLIT_FLAP_LAYOUT.defaultLetters, "entrance");
    const mod0 = plan.schedules[0]!;
    const step0 = mod0.steps[0]!;
    const poseEarly = evaluateSplitFlapModule(mod0, step0.startTime + step0.duration * 0.2, false);
    expect(poseEarly.isFlipping).toBe(true);
    expect(poseEarly.flapHalf).toBe("top");
    expect(poseEarly.flapChar).toBe(step0.fromChar);
    expect(poseEarly.staticTopChar).toBe(step0.toChar);

    const poseMid = evaluateSplitFlapModule(mod0, step0.startTime + step0.duration * 0.5, false);
    expect(poseMid.isFlipping).toBe(true);
    expect(poseMid.edgeVisibility).toBeGreaterThan(0.75);
    expect(poseMid.scaleY).toBeLessThan(0.15);

    const poseLate = evaluateSplitFlapModule(mod0, step0.startTime + step0.duration * 0.8, false);
    expect(poseLate.isFlipping).toBe(true);
    expect(poseLate.flapHalf).toBe("bottom");
    expect(poseLate.flapChar).toBe(step0.toChar);
    expect(poseLate.staticBottomChar).toBe(step0.fromChar);

    // 验证多实例挂载无 SVG clipPath ID 冲突，且完成后停 RAF、点击波浪刷新、切主题/尺寸不重播
    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });
    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) cb(nowMs);
    };

    const hostA = document.createElement("div");
    const hostB = document.createElement("div");
    document.body.append(hostA, hostB);

    try {
      const sfA = createSplitFlapArtwork();
      const sfB = createSplitFlapArtwork();
      expect(sfA.policy.idleMode).toBe("static-after-entrance");
      expect(sfA.policy.defaultLoop).toBe(false);

      sfA.mount(hostA, { theme: "light", width: 600, autoplay: true });
      sfB.mount(hostB, { theme: "dark", width: 408, autoplay: false });
      const idsA = [...hostA.querySelectorAll("clipPath")].map((el) => el.id);
      const idsB = [...hostB.querySelectorAll("clipPath")].map((el) => el.id);
      expect(idsA.length).toBe(2);
      expect(idsB.length).toBe(2);
      expect(idsA[0]).not.toBe(idsB[0]);

      // 推进至入场完成
      let now = 1000;
      flushFrame(now);
      for (let i = 0; i < Math.ceil((plan.totalDuration + 0.5) / 0.05); i++) {
        now += 50;
        flushFrame(now);
      }
      expect(sfA.getState().phase).toBe("idle");
      expect(sfA.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 切主题与尺寸不触发重播
      const rafBefore = rafSpy.mock.calls.length;
      sfA.setTheme("dark");
      sfA.setSize(280);
      expect(sfA.getState().phase).toBe("idle");
      expect(sfA.getState().rafActive).toBe(false);
      expect(rafSpy.mock.calls.length).toBe(rafBefore);

      // 点击触发独立波浪交互（interaction），完成后再次停 RAF
      hostA.querySelector("svg")?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(sfA.getState().phase).toBe("interaction");
      expect(sfA.getState().rafActive).toBe(true);
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 80; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(sfA.getState().phase).toBe("idle");
      expect(sfA.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 确定性 renderAt
      sfA.renderAt(1.25, { phase: "entrance", theme: "light" });
      const snap1 = hostA.innerHTML;
      sfA.renderAt(1.25, { phase: "entrance", theme: "light" });
      expect(hostA.innerHTML).toBe(snap1);

      sfA.destroy();
      sfB.destroy();
      expect(activeRafs.size).toBe(0);
    } finally {
      hostA.remove();
      hostB.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it("07 Signal Capture 骨架安全边界、真实路径形变、点击穿行脉冲与静止停帧策略校验", () => {
    const skel = buildSignalWordmarkSkeleton(34);
    expect(skel.strokes.length).toBeGreaterThanOrEqual(20);
    expect(skel.bounds.x).toBeGreaterThan(20);
    expect(skel.bounds.x + skel.bounds.width).toBeLessThan(580);

    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });
    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) cb(nowMs);
    };

    const host = document.createElement("div");
    document.body.append(host);

    try {
      const sc = createSignalCaptureArtwork();
      expect(sc.policy.idleMode).toBe("static-after-entrance");
      expect(sc.policy.defaultLoop).toBe(false);

      sc.mount(host, { theme: "light", width: 600, autoplay: true });
      expect(sc.getState().loop).toBe(false);

      // 校验存在真实的自由波形 -> 折叠中 -> 锁定态几何路径形变
      sc.renderAt(0.45, { phase: "entrance", theme: "light" });
      const freeWaveD = host.querySelector(".sc-free-wave-layer path.sc-main-stroke")?.getAttribute("d") ?? "";
      expect(freeWaveD.length).toBeGreaterThan(40);

      sc.renderAt(1.85, { phase: "entrance", theme: "light" });
      const midStrokeD = host.querySelector(".sc-main-layer path")?.getAttribute("d") ?? "";

      sc.renderAt(0, { phase: "idle", theme: "light" });
      const lockedStrokeD = host.querySelector(".sc-main-layer path")?.getAttribute("d") ?? "";
      expect(midStrokeD.length).toBeGreaterThan(20);
      expect(lockedStrokeD.length).toBeGreaterThan(20);
      expect(midStrokeD).not.toBe(lockedStrokeD);

      // 校验确定性 renderAt
      sc.renderAt(1.85, { phase: "entrance", theme: "light" });
      expect(host.querySelector(".sc-main-layer path")?.getAttribute("d")).toBe(midStrokeD);

      // 重新播放并运行至自然锁定停止 RAF
      sc.replay();
      let now = 2000;
      flushFrame(now);
      for (let i = 0; i < 110; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(sc.getState().phase).toBe("idle");
      expect(sc.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 切主题与尺寸不触发重播
      const rafCalls = rafSpy.mock.calls.length;
      sc.setTheme("dark");
      sc.setSize(280);
      expect(sc.getState().phase).toBe("idle");
      expect(sc.getState().rafActive).toBe(false);
      expect(rafSpy.mock.calls.length).toBe(rafCalls);

      // 点击触发穿行脉冲（interaction），与重播不同，完成后再次停 RAF
      host.querySelector("svg")?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(sc.getState().phase).toBe("interaction");
      expect(sc.getState().rafActive).toBe(true);
      now += 50;
      flushFrame(now);
      for (let i = 0; i < 65; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(sc.getState().phase).toBe("idle");
      expect(sc.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      sc.destroy();
      expect(activeRafs.size).toBe(0);
    } finally {
      host.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it("01 Film Projector V2-A、08 Darkroom Print 与 09 Origami Courier 多实例 ID 隔离、几何保真与生命周期停帧全校验", () => {
    let nextRafId = 1;
    const activeRafs = new Map<number, FrameRequestCallback>();
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      const id = nextRafId++;
      activeRafs.set(id, cb);
      return id;
    });
    const cancelSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
      activeRafs.delete(id);
    });
    const flushFrame = (nowMs: number): void => {
      const entries = [...activeRafs.entries()];
      activeRafs.clear();
      for (const [, cb] of entries) cb(nowMs);
    };

    const hostA = document.createElement("div");
    const hostB = document.createElement("div");
    document.body.append(hostA, hostB);

    try {
      // 1. 01 Film Projector V2-A：双实例 defs ID 隔离、连续静息、Quiet/Suspended 停 RAF
      const fpA = createFilmProjectorArtwork();
      const fpB = createFilmProjectorArtwork();
      expect(fpA.id).toBe("film-projector");
      expect(fpA.policy.idleMode).toBe("continuous");
      fpA.mount(hostA, { theme: "light", width: 600, autoplay: true });
      fpB.mount(hostB, { theme: "dark", width: 432, autoplay: false });
      const fpGradA = hostA.querySelector("linearGradient")?.id;
      const fpGradB = hostB.querySelector("linearGradient")?.id;
      expect(fpGradA).toBeTruthy();
      expect(fpGradB).toBeTruthy();
      expect(fpGradA).not.toBe(fpGradB);
      expect(hostA.querySelectorAll(".cinema-reel").length).toBe(2);
      fpA.setQuiet(true);
      expect(fpA.getState().rafActive).toBe(false);
      fpA.setQuiet(false);
      expect(fpA.getState().rafActive).toBe(true);
      fpA.suspend();
      expect(fpA.getState().rafActive).toBe(false);
      fpA.destroy();
      fpB.destroy();
      expect(activeRafs.size).toBe(0);

      // 2. 08 Darkroom Print：114 局部显影斑块、多实例 ID 隔离、完成后卸载显影滤镜并停 RAF、点击平滑重拍
      const dpA = createDarkroomPrintArtwork();
      const dpB = createDarkroomPrintArtwork();
      expect(dpA.id).toBe("darkroom-print");
      expect(dpA.policy.idleMode).toBe("static-after-entrance");
      expect(dpA.policy.defaultLoop).toBe(false);
      dpA.mount(hostA, { theme: "light", width: 600, autoplay: true });
      dpB.mount(hostB, { theme: "dark", width: 432, autoplay: false });
      expect(hostA.querySelector("mask")?.id).not.toBe(hostB.querySelector("mask")?.id);
      expect(hostA.querySelectorAll("mask rect").length).toBeGreaterThanOrEqual(115);

      // 显影中挂载 mask & filter
      dpA.renderAt(2.5, { phase: "entrance", theme: "light" });
      const latent = hostA.querySelector(".darkroom-latent");
      expect(latent?.getAttribute("mask")).toContain("developMask");
      expect(latent?.getAttribute("filter")).toContain("devblur");

      // 完整跑完入场（5.5s）后进入 idle、停 RAF 且卸载显影滤镜
      dpA.replay();
      let now = 1000;
      flushFrame(now);
      for (let i = 0; i < 120; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(dpA.getState().phase).toBe("idle");
      expect(dpA.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);
      expect(latent?.hasAttribute("mask")).toBe(false);
      expect(latent?.hasAttribute("filter")).toBe(false);

      // 切主题与尺寸不重播
      const dpRafBefore = rafSpy.mock.calls.length;
      dpA.setTheme("dark");
      dpA.setSize(280);
      expect(dpA.getState().rafActive).toBe(false);
      expect(rafSpy.mock.calls.length).toBe(dpRafBefore);

      // 点击触发带平滑过渡的重新拍摄（interaction）并在结束后再次停 RAF
      hostA.querySelector("svg")?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(dpA.getState().phase).toBe("interaction");
      expect(dpA.getState().rafActive).toBe(true);
      for (let i = 0; i < 130; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(dpA.getState().phase).toBe("idle");
      expect(dpA.getState().rafActive).toBe(false);
      dpA.destroy();
      dpB.destroy();

      // 3. 09 Origami Courier：程序化纸带字形几何连续性、纸飞机终点停驻与单次停帧
      const layout = buildOrigamiWordLayout("MEDIA FETCHER");
      expect(layout.length).toBe(12);
      // 校验同一笔画相邻纸带段在展开全过程共享精确折痕边（0.00px 裂缝）
      for (const letter of layout) {
        const posesMid = evaluateOrigamiLetterAt(letter, 2.2);
        for (let i = 1; i < letter.parts.length; i++) {
          if (letter.parts[i]!.k > 0) {
            const prevEnd = posesMid[i - 1]!.endEdge;
            const curStartA = posesMid[i]!.hingeA;
            const curStartB = posesMid[i]!.hingeB;
            expect(Math.hypot(curStartA[0] - prevEnd[0][0], curStartA[1] - prevEnd[0][1])).toBeLessThan(1e-6);
            expect(Math.hypot(curStartB[0] - prevEnd[1][0], curStartB[1] - prevEnd[1][1])).toBeLessThan(1e-6);
          }
        }
      }
      const endSample = sampleOrigamiFlight(1);
      expect(endSample.x).toBeCloseTo(538, 1);
      expect(endSample.y).toBeCloseTo(42, 1);

      const oc = createOrigamiCourierArtwork();
      expect(oc.id).toBe("origami-courier");
      expect(oc.policy.idleMode).toBe("static-after-entrance");
      expect(oc.policy.defaultLoop).toBe(false);
      oc.mount(hostA, { theme: "light", width: 600, autoplay: true });
      expect(hostA.querySelectorAll(".origami-letter").length).toBe(12);

      flushFrame(now);
      for (let i = 0; i < 110; i++) {
        now += 50;
        flushFrame(now);
      }
      expect(oc.getState().phase).toBe("idle");
      expect(oc.getState().rafActive).toBe(false);
      expect(activeRafs.size).toBe(0);

      // 切主题与尺寸不重播，点击重新起飞展开
      const ocRafBefore = rafSpy.mock.calls.length;
      oc.setTheme("dark");
      oc.setSize(432);
      expect(oc.getState().rafActive).toBe(false);
      expect(rafSpy.mock.calls.length).toBe(ocRafBefore);

      hostA.querySelector("svg")?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      expect(oc.getState().phase).toBe("entrance");
      expect(oc.getState().rafActive).toBe(true);
      oc.destroy();
      expect(activeRafs.size).toBe(0);
    } finally {
      hostA.remove();
      hostB.remove();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });
});
