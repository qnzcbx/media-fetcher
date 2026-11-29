/**
 * 草木成字（Botanical Logo）Media Fetcher 专属植物字形骨架与时间依赖编排
 *
 * 严格遵循植物真实生长逻辑：
 * - 两颗独立种子（Seed 1 位于 Media 的 M 下方，Seed 2 位于 Fetcher 的 F 下方）
 * - Seed 1 萌发 -> 抽芽 -> 主藤与分枝并行编织 Media -> 地下细根向右延伸 -> Seed 2 萌发 -> 编织 Fetcher -> 花叶舒展静止
 * - 所有子枝条起点与启动时刻由编译器自动锁定至父枝对应锚点（0px 脱节、绝不提前悬空生长）
 * - 所有叶片与花苞严格挂载在已生长到达的枝条锚点之上
 */

import type { Point2D } from "../../core/types";
import {
  buildSampledVinePath,
  createSeededRng,
  inverseBotanicalGrowthEase,
  pointsToSmoothCubics,
  type CubicSegment,
  type SampledVinePath,
} from "./math";

export type BranchRole = "root" | "main" | "secondary" | "tendril";
export type LeafTone = "mature" | "sage" | "sprout";
export type PlantGroup = 1 | 2;

export interface SeedSpec {
  readonly id: "seed-1" | "seed-2";
  readonly plant: PlantGroup;
  readonly pos: Point2D;
  readonly startTime: number;
  readonly crackDuration: number;
}

export interface BranchSpec {
  readonly id: string;
  readonly plant: PlantGroup;
  readonly role: BranchRole;
  readonly parentId?: string;
  readonly parentAnchorU?: number;
  readonly explicitStartTime?: number;
  readonly delayAfterAnchor?: number;
  readonly duration: number;
  readonly startWidth: number;
  readonly endWidth: number;
  readonly segments?: readonly CubicSegment[];
  readonly points?: readonly Point2D[];
  readonly tension?: number;
  readonly tipTaper?: number;
  readonly snapStartToParent?: boolean;
}

export interface LeafSpec {
  readonly id: string;
  readonly branchId: string;
  readonly anchorU: number;
  readonly side: 1 | -1;
  readonly angleOffsetDeg: number;
  readonly length: number;
  readonly width: number;
  readonly tone: LeafTone;
  readonly delayAfterAnchor?: number;
  readonly duration?: number;
}

export interface BlossomSpec {
  readonly id: string;
  readonly branchId: string;
  readonly anchorU: number;
  readonly radius: number;
  readonly petals: number;
  readonly delayAfterAnchor?: number;
  readonly duration?: number;
  readonly isBud?: boolean;
}

export interface CompiledBranch {
  readonly id: string;
  readonly plant: PlantGroup;
  readonly role: BranchRole;
  readonly parentId: string | null;
  readonly parentAnchorU: number;
  readonly parentAnchorPoint: Point2D | null;
  readonly startTime: number;
  readonly duration: number;
  readonly endTime: number;
  readonly startWidth: number;
  readonly endWidth: number;
  readonly tipTaper: number;
  readonly path: SampledVinePath;
}

export interface CompiledLeaf {
  readonly id: string;
  readonly branchId: string;
  readonly anchorU: number;
  readonly anchorPoint: Point2D;
  readonly baseAngleDeg: number;
  readonly length: number;
  readonly width: number;
  readonly asymmetry: number;
  readonly tone: LeafTone;
  readonly startTime: number;
  readonly duration: number;
}

export interface CompiledBlossom {
  readonly id: string;
  readonly branchId: string;
  readonly anchorU: number;
  readonly anchorPoint: Point2D;
  readonly radius: number;
  readonly petals: number;
  readonly isBud: boolean;
  readonly startTime: number;
  readonly duration: number;
}

export interface RelayPulseSpec {
  readonly from: Point2D;
  readonly to: Point2D;
  readonly startTime: number;
  readonly duration: number;
}

export interface CompiledBotanicalModel {
  readonly seeds: readonly SeedSpec[];
  readonly relay: RelayPulseSpec;
  readonly branches: readonly CompiledBranch[];
  readonly leaves: readonly CompiledLeaf[];
  readonly blossoms: readonly CompiledBlossom[];
  readonly totalDuration: number;
  readonly wordBoxes: {
    readonly media: { readonly x: number; readonly y: number; readonly width: number; readonly height: number };
    readonly fetcher: { readonly x: number; readonly y: number; readonly width: number; readonly height: number };
  };
}

const pt = (x: number, y: number): Point2D => ({ x, y });

const SEEDS: readonly SeedSpec[] = [
  { id: "seed-1", plant: 1, pos: pt(60, 155), startTime: 0.0, crackDuration: 0.52 },
  { id: "seed-2", plant: 2, pos: pt(306, 155), startTime: 3.68, crackDuration: 0.52 },
];

/** 两株植物之间的轻盈自然接力节奏（无横贯硬根线，仅在 Media 成形后传递柔和生命波动唤醒 Seed 2） */
const RELAY_PULSE: RelayPulseSpec = {
  from: pt(60, 155),
  to: pt(306, 155),
  startTime: 2.95,
  duration: 0.88,
};

/**
 * 针对 Media Fetcher 精细手工编排的有机植物字形骨架：
 * - 所有主干均具备自然微弧与真实粗细渐收（根部 5.6px -> 主干 4.0px -> 次枝 2.4px -> 连接细藤 1.6px -> 卷须 0.65px）
 * - 字母间连接采用轻柔下垂/上挑细蔓，彻底消除生硬的粗底线感，确保首页与 280px 下字形极度清晰
 * - Media 全部主笔画于 t ≈ 3.65s 基本成形，此时地下联络细根恰好抵达 Seed 2 并触发第二株植物破土
 */
const RAW_BRANCHES: readonly BranchSpec[] = [
  // ==================== 第一株植物：Media ====================
  {
    id: "root-1a",
    plant: 1,
    role: "root",
    explicitStartTime: 0.14,
    duration: 0.42,
    startWidth: 2.3,
    endWidth: 0.6,
    points: [pt(60, 156), pt(50, 165), pt(38, 170)],
  },
  {
    id: "root-1b",
    plant: 1,
    role: "root",
    explicitStartTime: 0.20,
    duration: 0.40,
    startWidth: 2.2,
    endWidth: 0.6,
    points: [pt(60, 156), pt(70, 166), pt(83, 170)],
  },

  // M 左主干（自然微弯向上挺拔抽升，根部粗壮饱满）
  {
    id: "m-left-trunk",
    plant: 1,
    role: "main",
    explicitStartTime: 0.34,
    duration: 0.60,
    startWidth: 5.8,
    endWidth: 4.1,
    segments: [
      { p0: pt(60, 154), p1: pt(56, 144), p2: pt(53, 134), p3: pt(53, 122) },
      { p0: pt(53, 122), p1: pt(52, 98), p2: pt(55, 76), p3: pt(59, 58) },
    ],
  },
  // M 左顶柔嫩卷须（优雅向外卷绕收梢）
  {
    id: "m-left-tendril",
    plant: 1,
    role: "tendril",
    parentId: "m-left-trunk",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.03,
    duration: 0.44,
    startWidth: 1.7,
    endWidth: 0.55,
    points: [pt(59, 58), pt(50, 48), pt(41, 51), pt(41, 59), pt(47, 58)],
  },
  // M 中心谷与右峰主藤（带手写植物自然弧度，避免生硬折尺感）
  {
    id: "m-body-right",
    plant: 1,
    role: "main",
    parentId: "m-left-trunk",
    parentAnchorU: 0.97,
    delayAfterAnchor: 0.0,
    duration: 0.80,
    startWidth: 4.4,
    endWidth: 3.7,
    segments: [
      { p0: pt(59, 58), p1: pt(66, 76), p2: pt(75, 97), p3: pt(86, 113) },
      { p0: pt(86, 113), p1: pt(96, 97), p2: pt(105, 74), p3: pt(113, 58) },
      { p0: pt(113, 58), p1: pt(116, 80), p2: pt(117, 108), p3: pt(118, 134) },
    ],
  },
  // M -> e 纤细柔韧连枝
  {
    id: "m-to-e-runner",
    plant: 1,
    role: "tendril",
    parentId: "m-body-right",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.16,
    startWidth: 2.3,
    endWidth: 2.1,
    points: [pt(118, 134), pt(125, 135), pt(132, 114)],
  },
  // e1（平滑圆润的花体植物 e，切线连续无折角）
  {
    id: "e1-loop",
    plant: 1,
    role: "main",
    parentId: "m-to-e-runner",
    parentAnchorU: 0.95,
    delayAfterAnchor: 0.0,
    duration: 0.56,
    startWidth: 3.4,
    endWidth: 3.2,
    segments: [
      // 斜上横眼线平滑过渡至右肩
      { p0: pt(132, 114), p1: pt(143, 112), p2: pt(157, 106), p3: pt(158, 97) },
      // 柔和圆顶转左脊
      { p0: pt(158, 97), p1: pt(158, 88), p2: pt(142, 85), p3: pt(134, 96) },
      // 流畅左脊至底弧
      { p0: pt(134, 96), p1: pt(126, 108), p2: pt(130, 132), p3: pt(146, 136) },
      // 底弧自然微扬收笔
      { p0: pt(146, 136), p1: pt(155, 137), p2: pt(161, 133), p3: pt(165, 129) },
    ],
  },
  // e -> d 轻柔低弧连接细藤（显著细于字母主干，不形成粗底线）
  {
    id: "e-to-d-runner",
    plant: 1,
    role: "tendril",
    parentId: "e1-loop",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.18,
    startWidth: 1.9,
    endWidth: 1.9,
    points: [pt(165, 129), pt(180, 138), pt(196, 133)],
  },
  // d 高耸主干（微带有机弧度，顶部自然向右上舒展）
  {
    id: "d-ascender",
    plant: 1,
    role: "main",
    parentId: "e-to-d-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.52,
    startWidth: 4.1,
    endWidth: 2.3,
    segments: [
      { p0: pt(196, 133), p1: pt(195, 109), p2: pt(195, 79), p3: pt(198, 52) },
      { p0: pt(198, 52), p1: pt(200, 45), p2: pt(206, 44), p3: pt(210, 49) },
    ],
  },
  // d 左侧圆腹分枝（从主干腰部拱出并收拢回主干下侧）
  {
    id: "d-bowl",
    plant: 1,
    role: "main",
    parentId: "d-ascender",
    parentAnchorU: 0.42,
    delayAfterAnchor: 0.01,
    duration: 0.48,
    startWidth: 3.6,
    endWidth: 3.2,
    segments: [
      { p0: pt(195, 98), p1: pt(190, 88), p2: pt(175, 87), p3: pt(169, 99) },
      { p0: pt(169, 99), p1: pt(163, 113), p2: pt(168, 133), p3: pt(182, 136) },
      { p0: pt(182, 136), p1: pt(190, 137), p2: pt(194, 131), p3: pt(196, 122) },
    ],
  },
  // d -> i 细韧微弯连接须
  {
    id: "d-to-i-runner",
    plant: 1,
    role: "tendril",
    parentId: "e-to-d-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.06,
    duration: 0.18,
    startWidth: 1.85,
    endWidth: 1.85,
    points: [pt(196, 133), pt(206, 137), pt(215, 134)],
  },
  // i 竖直嫩干（略带柔和弧度）
  {
    id: "i-stem",
    plant: 1,
    role: "main",
    parentId: "d-to-i-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.34,
    startWidth: 3.8,
    endWidth: 2.8,
    segments: [{ p0: pt(215, 134), p1: pt(214, 120), p2: pt(215, 104), p3: pt(216, 90) }],
  },
  // i 顶部极细拱芽须（托起清晰花苞圆点）
  {
    id: "i-dot-shoot",
    plant: 1,
    role: "tendril",
    parentId: "i-stem",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.01,
    duration: 0.32,
    startWidth: 1.15,
    endWidth: 0.6,
    points: [pt(216, 90), pt(219, 80), pt(216, 70)],
  },
  // i -> a 轻盈低弧连接细藤（避免厚重平直底线）
  {
    id: "i-to-a-runner",
    plant: 1,
    role: "tendril",
    parentId: "d-to-i-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.10,
    duration: 0.24,
    startWidth: 1.8,
    endWidth: 1.9,
    points: [pt(215, 134), pt(234, 140), pt(254, 134)],
  },
  // a 右侧竖干
  {
    id: "a-right-stem",
    plant: 1,
    role: "main",
    parentId: "i-to-a-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.36,
    startWidth: 3.8,
    endWidth: 2.8,
    segments: [{ p0: pt(254, 134), p1: pt(253, 120), p2: pt(254, 104), p3: pt(254, 90) }],
  },
  // a 左侧圆腹分枝
  {
    id: "a-bowl",
    plant: 1,
    role: "main",
    parentId: "a-right-stem",
    parentAnchorU: 0.78,
    delayAfterAnchor: 0.0,
    duration: 0.44,
    startWidth: 3.5,
    endWidth: 3.1,
    segments: [
      { p0: pt(254, 99), p1: pt(249, 88), p2: pt(235, 87), p3: pt(229, 99) },
      { p0: pt(229, 99), p1: pt(223, 112), p2: pt(228, 132), p3: pt(241, 136) },
      { p0: pt(241, 136), p1: pt(248, 137), p2: pt(253, 131), p3: pt(254, 122) },
    ],
  },
  // a 尾部柔美卷曲收梢
  {
    id: "a-tail",
    plant: 1,
    role: "tendril",
    parentId: "i-to-a-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.10,
    duration: 0.36,
    startWidth: 2.1,
    endWidth: 0.65,
    points: [pt(254, 134), pt(263, 136), pt(271, 129), pt(268, 123)],
  },

  // ==================== 第二株植物：Fetcher（通过节奏接力独立萌发，无横向硬连接根线） ====================
  {
    id: "root-2a",
    plant: 2,
    role: "root",
    explicitStartTime: 3.80,
    duration: 0.40,
    startWidth: 2.1,
    endWidth: 0.55,
    points: [pt(306, 156), pt(296, 166), pt(285, 170)],
  },
  {
    id: "root-2b",
    plant: 2,
    role: "root",
    explicitStartTime: 3.84,
    duration: 0.40,
    startWidth: 2.1,
    endWidth: 0.55,
    points: [pt(306, 156), pt(316, 167), pt(329, 170)],
  },

  // F 挺拔主干与优雅弧形顶冠（自然有机曲线）
  {
    id: "f-trunk",
    plant: 2,
    role: "main",
    explicitStartTime: 3.96,
    duration: 0.72,
    startWidth: 5.6,
    endWidth: 3.2,
    segments: [
      { p0: pt(306, 154), p1: pt(304, 142), p2: pt(303, 130), p3: pt(304, 114) },
      { p0: pt(304, 114), p1: pt(304, 92), p2: pt(305, 70), p3: pt(309, 57) },
      // F 顶冠轻盈微拱向右舒展
      { p0: pt(309, 57), p1: pt(320, 52), p2: pt(335, 53), p3: pt(347, 55) },
      { p0: pt(347, 55), p1: pt(353, 55), p2: pt(356, 51), p3: pt(354, 47) },
    ],
  },
  // F 中部横枝（自然微弧）
  {
    id: "f-crossbar",
    plant: 2,
    role: "secondary",
    parentId: "f-trunk",
    parentAnchorU: 0.45,
    delayAfterAnchor: 0.02,
    duration: 0.38,
    startWidth: 3.6,
    endWidth: 2.0,
    segments: [{ p0: pt(304, 96), p1: pt(315, 93), p2: pt(327, 94), p3: pt(338, 95) }],
  },
  // F -> e2 柔和蔓延细藤
  {
    id: "f-to-e-runner",
    plant: 2,
    role: "tendril",
    parentId: "f-trunk",
    parentAnchorU: 0.16,
    delayAfterAnchor: 0.22,
    duration: 0.30,
    startWidth: 2.1,
    endWidth: 2.0,
    points: [pt(304, 133), pt(325, 139), pt(348, 114)],
  },
  // e2（平滑圆润）
  {
    id: "e2-loop",
    plant: 2,
    role: "main",
    parentId: "f-to-e-runner",
    parentAnchorU: 0.95,
    delayAfterAnchor: 0.0,
    duration: 0.56,
    startWidth: 3.4,
    endWidth: 3.2,
    segments: [
      { p0: pt(348, 114), p1: pt(358, 112), p2: pt(372, 106), p3: pt(373, 97) },
      { p0: pt(373, 97), p1: pt(373, 88), p2: pt(358, 85), p3: pt(350, 96) },
      { p0: pt(350, 96), p1: pt(342, 108), p2: pt(346, 132), p3: pt(361, 136) },
      { p0: pt(361, 136), p1: pt(370, 137), p2: pt(376, 133), p3: pt(381, 129) },
    ],
  },
  // t 竖直高干（柔缓微弓）
  {
    id: "t-stem",
    plant: 2,
    role: "main",
    parentId: "e2-loop",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.48,
    startWidth: 3.8,
    endWidth: 2.3,
    segments: [
      { p0: pt(381, 129), p1: pt(386, 135), p2: pt(391, 135), p3: pt(392, 128) },
      { p0: pt(392, 128), p1: pt(391, 108), p2: pt(392, 82), p3: pt(394, 62) },
    ],
  },
  // t 左右双横枝
  {
    id: "t-cross-right",
    plant: 2,
    role: "secondary",
    parentId: "t-stem",
    parentAnchorU: 0.66,
    delayAfterAnchor: 0.02,
    duration: 0.30,
    startWidth: 3.0,
    endWidth: 1.6,
    points: [pt(392, 89), pt(401, 88), pt(410, 87)],
  },
  {
    id: "t-cross-left",
    plant: 2,
    role: "secondary",
    parentId: "t-stem",
    parentAnchorU: 0.66,
    delayAfterAnchor: 0.02,
    duration: 0.24,
    startWidth: 2.9,
    endWidth: 1.5,
    points: [pt(392, 89), pt(385, 89), pt(379, 90)],
  },
  // t -> c 纤细柔韧连藤
  {
    id: "t-to-c-runner",
    plant: 2,
    role: "tendril",
    parentId: "t-stem",
    parentAnchorU: 0.22,
    delayAfterAnchor: 0.06,
    duration: 0.24,
    startWidth: 1.9,
    endWidth: 2.0,
    points: [pt(392, 132), pt(409, 139), pt(428, 136)],
  },
  // c 左拱向上成形
  {
    id: "c-arch-up",
    plant: 2,
    role: "main",
    parentId: "t-to-c-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.48,
    startWidth: 3.6,
    endWidth: 2.2,
    segments: [
      { p0: pt(428, 136), p1: pt(415, 134), p2: pt(411, 114), p3: pt(417, 99) },
      { p0: pt(417, 99), p1: pt(422, 88), p2: pt(436, 87), p3: pt(444, 95) },
    ],
  },
  // c -> h 纤细低弯连藤
  {
    id: "c-to-h-runner",
    plant: 2,
    role: "tendril",
    parentId: "t-to-c-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.05,
    duration: 0.22,
    startWidth: 1.9,
    endWidth: 2.0,
    points: [pt(428, 136), pt(443, 138), pt(456, 134)],
  },
  // h 高耸主干（微带自然弯曲与顶部微翘）
  {
    id: "h-ascender",
    plant: 2,
    role: "main",
    parentId: "c-to-h-runner",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.48,
    startWidth: 4.1,
    endWidth: 2.3,
    segments: [
      { p0: pt(456, 134), p1: pt(455, 110), p2: pt(455, 78), p3: pt(458, 52) },
      { p0: pt(458, 52), p1: pt(460, 45), p2: pt(465, 44), p3: pt(469, 49) },
    ],
  },
  // h 拱肩与右腿
  {
    id: "h-arch-leg",
    plant: 2,
    role: "main",
    parentId: "h-ascender",
    parentAnchorU: 0.38,
    delayAfterAnchor: 0.01,
    duration: 0.46,
    startWidth: 3.7,
    endWidth: 3.3,
    segments: [
      { p0: pt(455, 104), p1: pt(461, 90), p2: pt(475, 86), p3: pt(482, 98) },
      { p0: pt(482, 98), p1: pt(486, 108), p2: pt(485, 124), p3: pt(486, 134) },
    ],
  },
  // h -> e3 纤细柔弯连藤
  {
    id: "h-to-e3-runner",
    plant: 2,
    role: "tendril",
    parentId: "h-arch-leg",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.14,
    startWidth: 2.1,
    endWidth: 2.0,
    points: [pt(486, 134), pt(492, 135), pt(497, 114)],
  },
  // e3（平滑圆润）
  {
    id: "e3-loop",
    plant: 2,
    role: "main",
    parentId: "h-to-e3-runner",
    parentAnchorU: 0.95,
    delayAfterAnchor: 0.0,
    duration: 0.54,
    startWidth: 3.4,
    endWidth: 3.2,
    segments: [
      { p0: pt(497, 114), p1: pt(507, 112), p2: pt(521, 106), p3: pt(522, 97) },
      { p0: pt(522, 97), p1: pt(522, 88), p2: pt(507, 85), p3: pt(499, 96) },
      { p0: pt(499, 96), p1: pt(491, 108), p2: pt(495, 132), p3: pt(510, 136) },
      { p0: pt(510, 136), p1: pt(519, 137), p2: pt(525, 133), p3: pt(529, 129) },
    ],
  },
  // r 竖直茎干
  {
    id: "r-stem",
    plant: 2,
    role: "main",
    parentId: "e3-loop",
    parentAnchorU: 0.96,
    delayAfterAnchor: 0.0,
    duration: 0.36,
    startWidth: 3.7,
    endWidth: 2.7,
    segments: [
      { p0: pt(529, 129), p1: pt(532, 135), p2: pt(534, 134), p3: pt(534, 127) },
      { p0: pt(534, 127), p1: pt(533, 112), p2: pt(534, 98), p3: pt(534, 89) },
    ],
  },
  // r 拱肩与尾梢精致螺旋卷须
  {
    id: "r-shoulder-tendril",
    plant: 2,
    role: "main",
    parentId: "r-stem",
    parentAnchorU: 0.66,
    delayAfterAnchor: 0.01,
    duration: 0.58,
    startWidth: 3.3,
    endWidth: 0.72,
    segments: [
      { p0: pt(534, 102), p1: pt(538, 90), p2: pt(549, 87), p3: pt(557, 93) },
      { p0: pt(557, 93), p1: pt(566, 92), p2: pt(572, 81), p3: pt(565, 74) },
      { p0: pt(565, 74), p1: pt(559, 69), p2: pt(552, 75), p3: pt(557, 81) },
    ],
  },
];

/**
 * 克制精选、形态饱满的叶片分布（25 片，大小层次分明，清晰衬托字形而绝不遮挡笔画）
 */
const RAW_LEAVES: readonly LeafSpec[] = [
  // Seed 1 第一对饱满子叶（Phase 2 破土抽芽核心视觉）
  { id: "coty-1L", branchId: "m-left-trunk", anchorU: 0.16, side: -1, angleOffsetDeg: -48, length: 16.5, width: 7.8, tone: "sprout", delayAfterAnchor: 0.04, duration: 0.44 },
  { id: "coty-1R", branchId: "m-left-trunk", anchorU: 0.18, side: 1, angleOffsetDeg: 46, length: 15.8, width: 7.4, tone: "sprout", delayAfterAnchor: 0.08, duration: 0.44 },
  // M 叶片点缀
  { id: "leaf-m-mid", branchId: "m-left-trunk", anchorU: 0.62, side: -1, angleOffsetDeg: -36, length: 17.5, width: 8.0, tone: "mature", delayAfterAnchor: 0.08 },
  { id: "leaf-m-peak-l", branchId: "m-left-tendril", anchorU: 0.36, side: -1, angleOffsetDeg: -32, length: 12.2, width: 5.6, tone: "sprout", delayAfterAnchor: 0.06 },
  { id: "leaf-m-peak-r", branchId: "m-body-right", anchorU: 0.62, side: -1, angleOffsetDeg: -34, length: 16.0, width: 7.2, tone: "sage", delayAfterAnchor: 0.08 },
  { id: "leaf-m-valley", branchId: "m-body-right", anchorU: 0.34, side: 1, angleOffsetDeg: 42, length: 13.5, width: 6.2, tone: "sage", delayAfterAnchor: 0.12 },
  // e1 叶片
  { id: "leaf-e1-top", branchId: "e1-loop", anchorU: 0.48, side: -1, angleOffsetDeg: -36, length: 13.8, width: 6.2, tone: "sage", delayAfterAnchor: 0.10 },
  // d 叶片（上伸干与圆腹外侧）
  { id: "leaf-d-top-l", branchId: "d-ascender", anchorU: 0.78, side: -1, angleOffsetDeg: -40, length: 16.5, width: 7.4, tone: "mature", delayAfterAnchor: 0.06 },
  { id: "leaf-d-top-r", branchId: "d-ascender", anchorU: 0.88, side: 1, angleOffsetDeg: 32, length: 12.8, width: 5.8, tone: "sprout", delayAfterAnchor: 0.10 },
  { id: "leaf-d-bowl", branchId: "d-bowl", anchorU: 0.56, side: 1, angleOffsetDeg: 38, length: 12.0, width: 5.5, tone: "sage", delayAfterAnchor: 0.12 },
  // a 叶片（保留 2 片轻微延后舒展，与 Fetcher 生长自然衔接）
  { id: "leaf-a-top", branchId: "a-bowl", anchorU: 0.28, side: 1, angleOffsetDeg: 32, length: 13.2, width: 6.0, tone: "sage", delayAfterAnchor: 0.18 },
  { id: "leaf-a-tail", branchId: "a-tail", anchorU: 0.65, side: -1, angleOffsetDeg: -26, length: 13.8, width: 6.2, tone: "sprout", delayAfterAnchor: 0.32, duration: 0.50 },

  // Seed 2 第一对饱满子叶（Phase 4 第二次萌发标志）
  { id: "coty-2L", branchId: "f-trunk", anchorU: 0.11, side: -1, angleOffsetDeg: -48, length: 16.0, width: 7.5, tone: "sprout", delayAfterAnchor: 0.04, duration: 0.42 },
  { id: "coty-2R", branchId: "f-trunk", anchorU: 0.13, side: 1, angleOffsetDeg: 46, length: 15.2, width: 7.2, tone: "sprout", delayAfterAnchor: 0.08, duration: 0.42 },
  // F 叶片
  { id: "leaf-f-mid", branchId: "f-trunk", anchorU: 0.38, side: -1, angleOffsetDeg: -38, length: 17.0, width: 7.8, tone: "mature", delayAfterAnchor: 0.08 },
  { id: "leaf-f-top", branchId: "f-trunk", anchorU: 0.76, side: -1, angleOffsetDeg: -34, length: 15.8, width: 7.2, tone: "sage", delayAfterAnchor: 0.08 },
  { id: "leaf-f-bar", branchId: "f-crossbar", anchorU: 0.84, side: -1, angleOffsetDeg: -28, length: 12.5, width: 5.6, tone: "sprout", delayAfterAnchor: 0.06 },
  // e2 & t 叶片
  { id: "leaf-e2-top", branchId: "e2-loop", anchorU: 0.48, side: -1, angleOffsetDeg: -36, length: 13.2, width: 6.0, tone: "sage", delayAfterAnchor: 0.10 },
  { id: "leaf-t-top", branchId: "t-stem", anchorU: 0.90, side: -1, angleOffsetDeg: -38, length: 13.6, width: 6.2, tone: "sprout", delayAfterAnchor: 0.06 },
  { id: "leaf-t-bar", branchId: "t-cross-right", anchorU: 0.85, side: -1, angleOffsetDeg: -24, length: 11.8, width: 5.4, tone: "sage", delayAfterAnchor: 0.08 },
  // c & h 叶片
  { id: "leaf-c-top", branchId: "c-arch-up", anchorU: 0.86, side: -1, angleOffsetDeg: -28, length: 12.8, width: 5.8, tone: "sprout", delayAfterAnchor: 0.08 },
  { id: "leaf-h-asc-l", branchId: "h-ascender", anchorU: 0.78, side: -1, angleOffsetDeg: -40, length: 16.2, width: 7.4, tone: "mature", delayAfterAnchor: 0.06 },
  { id: "leaf-h-asc-r", branchId: "h-ascender", anchorU: 0.90, side: 1, angleOffsetDeg: 32, length: 12.5, width: 5.6, tone: "sprout", delayAfterAnchor: 0.10 },
  // e3 & r 末端嫩叶
  { id: "leaf-e3-top", branchId: "e3-loop", anchorU: 0.48, side: -1, angleOffsetDeg: -36, length: 13.0, width: 5.8, tone: "sage", delayAfterAnchor: 0.08 },
  { id: "leaf-r-arch", branchId: "r-shoulder-tendril", anchorU: 0.34, side: -1, angleOffsetDeg: -34, length: 14.2, width: 6.4, tone: "sprout", delayAfterAnchor: 0.06 },
];

/** 3 处克制精致的花苞与小花点缀（i 点花苞、F 冠顶小花、r 末梢小花） */
const RAW_BLOSSOMS: readonly BlossomSpec[] = [
  { id: "bud-i-dot", branchId: "i-dot-shoot", anchorU: 0.98, radius: 4.3, petals: 5, isBud: true, delayAfterAnchor: 0.02, duration: 0.40 },
  { id: "blossom-f-tip", branchId: "f-trunk", anchorU: 0.98, radius: 5.6, petals: 5, isBud: false, delayAfterAnchor: 0.08, duration: 0.50 },
  { id: "blossom-r-tip", branchId: "r-shoulder-tendril", anchorU: 0.54, radius: 5.4, petals: 5, isBud: false, delayAfterAnchor: 0.12, duration: 0.52 },
];

export function compileBotanicalModel(): CompiledBotanicalModel {
  const rng = createSeededRng(20260373);
  const compiledMap = new Map<string, CompiledBranch>();
  const compiledBranches: CompiledBranch[] = [];

  for (const raw of RAW_BRANCHES) {
    let startTime = raw.explicitStartTime ?? 0;
    let parentAnchorPoint: Point2D | null = null;
    const parentAnchorU = raw.parentAnchorU ?? 0;

    if (raw.parentId) {
      const parent = compiledMap.get(raw.parentId);
      if (!parent) {
        throw new Error(`Botanical branch "${raw.id}" references unknown parent "${raw.parentId}"`);
      }
      const arrivalNorm = inverseBotanicalGrowthEase(parentAnchorU);
      const parentArrivalTime = parent.startTime + parent.duration * arrivalNorm;
      startTime = parentArrivalTime + (raw.delayAfterAnchor ?? 0);
      const anchorSample = parent.path.sampleAt(parentAnchorU);
      parentAnchorPoint = { x: anchorSample.x, y: anchorSample.y };
    }

    let segments: CubicSegment[];
    if (raw.segments && raw.segments.length > 0) {
      segments = raw.segments.map((seg, idx) => {
        if (idx === 0 && parentAnchorPoint && raw.snapStartToParent !== false) {
          return { ...seg, p0: parentAnchorPoint };
        }
        return seg;
      });
    } else if (raw.points && raw.points.length >= 2) {
      const pts = raw.points.map((p, idx) =>
        idx === 0 && parentAnchorPoint && raw.snapStartToParent !== false ? parentAnchorPoint : p,
      );
      segments = pointsToSmoothCubics(pts, raw.tension ?? 0.42);
    } else {
      throw new Error(`Botanical branch "${raw.id}" must define segments or points`);
    }

    const path = buildSampledVinePath(segments, raw.role === "root" ? 16 : 20);
    const compiled: CompiledBranch = {
      id: raw.id,
      plant: raw.plant,
      role: raw.role,
      parentId: raw.parentId ?? null,
      parentAnchorU,
      parentAnchorPoint,
      startTime,
      duration: raw.duration,
      endTime: startTime + raw.duration,
      startWidth: raw.startWidth,
      endWidth: raw.endWidth,
      tipTaper: raw.tipTaper ?? (raw.role === "tendril" || raw.role === "root" ? 0.24 : 0.36),
      path,
    };
    compiledMap.set(compiled.id, compiled);
    compiledBranches.push(compiled);
  }

  const compiledLeaves: CompiledLeaf[] = RAW_LEAVES.map((raw) => {
    const branch = compiledMap.get(raw.branchId);
    if (!branch) {
      throw new Error(`Leaf "${raw.id}" references unknown branch "${raw.branchId}"`);
    }
    const sample = branch.path.sampleAt(raw.anchorU);
    const arrivalNorm = inverseBotanicalGrowthEase(raw.anchorU);
    const startTime = branch.startTime + branch.duration * arrivalNorm + (raw.delayAfterAnchor ?? 0.06);
    const tangentDeg = (Math.atan2(sample.ty, sample.tx) * 180) / Math.PI;
    const baseAngleDeg = tangentDeg + raw.angleOffsetDeg;
    const asymmetry = (0.09 + rng() * 0.12) * raw.side;

    return {
      id: raw.id,
      branchId: raw.branchId,
      anchorU: raw.anchorU,
      anchorPoint: { x: sample.x, y: sample.y },
      baseAngleDeg,
      length: raw.length,
      width: raw.width,
      asymmetry,
      tone: raw.tone,
      startTime,
      duration: raw.duration ?? 0.46,
    };
  });

  const compiledBlossoms: CompiledBlossom[] = RAW_BLOSSOMS.map((raw) => {
    const branch = compiledMap.get(raw.branchId);
    if (!branch) {
      throw new Error(`Blossom "${raw.id}" references unknown branch "${raw.branchId}"`);
    }
    const sample = branch.path.sampleAt(raw.anchorU);
    const arrivalNorm = inverseBotanicalGrowthEase(raw.anchorU);
    const startTime = branch.startTime + branch.duration * arrivalNorm + (raw.delayAfterAnchor ?? 0.06);

    return {
      id: raw.id,
      branchId: raw.branchId,
      anchorU: raw.anchorU,
      anchorPoint: { x: sample.x, y: sample.y },
      radius: raw.radius,
      petals: raw.petals,
      isBud: Boolean(raw.isBud),
      startTime,
      duration: raw.duration ?? 0.48,
    };
  });

  let maxEnd = 6.2;
  for (const b of compiledBranches) maxEnd = Math.max(maxEnd, b.endTime);
  for (const l of compiledLeaves) maxEnd = Math.max(maxEnd, l.startTime + l.duration);
  for (const bl of compiledBlossoms) maxEnd = Math.max(maxEnd, bl.startTime + bl.duration);

  return {
    seeds: SEEDS,
    relay: RELAY_PULSE,
    branches: compiledBranches,
    leaves: compiledLeaves,
    blossoms: compiledBlossoms,
    totalDuration: Number((maxEnd + 0.35).toFixed(2)),
    wordBoxes: {
      media: { x: 40, y: 46, width: 232, height: 94 },
      fetcher: { x: 294, y: 46, width: 278, height: 94 },
    },
  };
}
