/**
 * 路线 C（Optical Glass / WebGL2）双纹理单通道 SDF 光学折射渲染器。
 *
 * 核心视觉设计（「它跳起来时，是一整块玻璃在飞」）：
 * - 将底层背景（页面底色 + 轨道填充 + 轨道边框）与前景文字（4 个 Tab 标签透明层）
 *   分别绘制到离屏 2D Canvas（uBg / uLabels），上传至全局共享唯一 1 个 WebGL2 上下文；
 * - 飞行态（uClarity → 1）彻底移除奶白色实体底层与厚白边：整个胶囊轮廓从中心到边缘均
 *   以连续 3D 凸面弯月形 SDF 法线折射 uBg 与 uLabels，轨道边框与经过的文字真实弯曲并
 *   轻微凸透镜放大，同时保持文字 100% 清晰对比度（绝不被白雾冲淡或产生明显红蓝彩边）；
 * - 静止态（uClarity → 0）平滑回归干净克制的静止胶囊色并无缝交回 DOM 渲染，零停帧开销；
 * - WebGL2 不可用或发生上下文丢失时返回 false，调用方自动无缝降级至路线 B（Spring Glass）。
 */

export interface OpticalDrawParams {
  canvasW: number;
  canvasH: number;
  dpr: number;
  cx: number;
  cy: number;
  hx: number;
  hy: number;
  clarity: number;
  refraction: number;
  rimLight: number;
  landingFlash: number;
  isDark: boolean;
  restRgb: [number, number, number];
}

const VERT_SRC = `#version 300 es
precision highp float;
const vec2 POS[4] = vec2[](vec2(-1.0,-1.0), vec2(1.0,-1.0), vec2(-1.0,1.0), vec2(1.0,1.0));
out vec2 vUv;
void main() {
  vec2 p = POS[gl_VertexID];
  vUv = p * 0.5 + 0.5;
  vUv.y = 1.0 - vUv.y;
  gl_Position = vec4(p, 0.0, 1.0);
}`;

const FRAG_SRC = `#version 300 es
precision highp float;
in vec2 vUv;
out vec4 outColor;

uniform sampler2D uBg;
uniform sampler2D uLabels;
uniform vec2 uSize;
uniform vec2 uCenter;
uniform vec2 uHalf;
uniform float uClarity;
uniform float uRefract;
uniform float uRim;
uniform float uFlash;
uniform float uDark;
uniform vec3 uRestRgb;

float sdCapsule(vec2 p, vec2 b, float r) {
  vec2 q = abs(p) - (b - vec2(r));
  return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - r;
}

vec2 sdGrad(vec2 p, vec2 b, float r) {
  float e = 0.45;
  float dx = sdCapsule(p + vec2(e, 0.0), b, r) - sdCapsule(p - vec2(e, 0.0), b, r);
  float dy = sdCapsule(p + vec2(0.0, e), b, r) - sdCapsule(p - vec2(0.0, e), b, r);
  vec2 g = vec2(dx, dy);
  float len = length(g);
  return len > 1e-4 ? g / len : vec2(0.0, -1.0);
}

void main() {
  vec2 px = vUv * uSize;
  vec2 rel = px - uCenter;
  float r = min(uHalf.x, uHalf.y);
  float d = sdCapsule(rel, uHalf, r);

  // 胶囊外柔化悬浮阴影（起跳后柔和扩散，不发脏）
  float shadowOffset = mix(1.0, 3.6, uClarity);
  float dShadow = sdCapsule(rel - vec2(0.0, shadowOffset), uHalf, r);
  float shadowSoft = mix(2.0, 6.2, uClarity);
  float shadowMask = exp(-max(dShadow, 0.0) / shadowSoft) * smoothstep(shadowSoft * 2.3, 0.0, dShadow);
  float shadowAlpha = shadowMask * mix(0.075, 0.145, uClarity) * mix(1.0, 2.35, uDark);

  float aa = 0.85;
  float inside = 1.0 - smoothstep(-aa, aa, d);
  if (inside <= 0.001) {
    outColor = vec4(0.0, 0.0, 0.0, shadowAlpha);
    return;
  }

  // 连续弯月形玻璃剖面：整块胶囊从中心到边缘无断层过渡，无厚外壳
  float bevel = max(4.2, r * 0.54);
  float u = clamp(-d / bevel, 0.0, 1.0); // 0=外缘, 1=内部平缓拱顶
  float edgeBand = 1.0 - u;
  float meniscus = pow(edgeBand, 2.25);

  vec2 n = sdGrad(rel, uHalf, r);

  // 真实光学弯曲折射 + 轻微中心凸透镜放大（覆盖整块胶囊轮廓）
  float bendBg = (1.0 + 5.8 * uClarity) * uRefract * meniscus;
  float bendLbl = (0.6 + 3.0 * uClarity) * uRefract * meniscus;
  float centerZoom = 1.0 - 0.055 * uClarity * uRefract * (0.35 + 0.65 * u);
  vec2 zoomedPx = uCenter + rel * centerZoom;
  vec2 uvBg = clamp((zoomedPx - n * bendBg) / uSize, vec2(0.002), vec2(0.998));
  vec2 uvLbl = clamp((zoomedPx - n * bendLbl) / uSize, vec2(0.002), vec2(0.998));

  // 背景轨道允许极微弱外缘色散（仅在最外沿弯月带生效，避免彩边污染文字）
  float bgDisp = 0.22 * uClarity * uRefract * pow(edgeBand, 3.2);
  vec2 uvBgR = clamp((zoomedPx - n * (bendBg + bgDisp)) / uSize, vec2(0.002), vec2(0.998));
  vec2 uvBgB = clamp((zoomedPx - n * (bendBg - bgDisp)) / uSize, vec2(0.002), vec2(0.998));

  vec3 bgRefracted;
  bgRefracted.r = texture(uBg, uvBgR).r;
  bgRefracted.g = texture(uBg, uvBg).g;
  bgRefracted.b = texture(uBg, uvBgB).b;

  // 静止态为干净胶囊色，起跳后平滑化作高通透水晶玻璃体（彻底消除奶白色外壳）
  float restBlend = pow(1.0 - uClarity, 1.5);
  float crystalTint = mix(0.025, 0.065, uDark);
  float bodyTintMix = mix(crystalTint, 0.96, restBlend);
  vec3 glassBody = mix(bgRefracted, uRestRgb, bodyTintMix);

  // 玻璃内部轻微通透聚光（像透明水晶块折射环境光，而非奶白底）
  vec2 normRel = rel / max(uHalf, vec2(1.0));
  float caustic = smoothstep(1.1, -0.35, normRel.y + normRel.x * 0.25) * uClarity;
  glassBody += mix(vec3(0.026, 0.034, 0.042), vec3(0.052, 0.066, 0.082), uDark) * caustic;

  // 标签文字走同一套连续弯月光学折射 UV，但零色散、无底边折叠且保持 100% 锐利字色
  vec4 lbl = texture(uLabels, uvLbl);
  vec3 col = mix(glassBody, lbl.rgb, lbl.a);

  // 玻璃外缘光学质感：极细 1px 级菲涅尔高光弧 + 浅色下柔和折射暗廓（拒绝粗白圈）
  vec2 lightDir = normalize(vec2(-0.42, -0.91));
  float specTop = max(dot(n, lightDir), 0.0);
  float specBot = max(dot(n, -lightDir), 0.0);

  // 极细玻璃边界折射轮廓（让通透玻璃在浅色底上轮廓锐利如水晶，不靠白壳勾边）
  float contourLine = smoothstep(1.25, 0.0, abs(d + 0.5));
  vec3 darkContour = mix(vec3(0.08, 0.13, 0.20), vec3(0.0, 0.0, 0.0), uDark);
  float contourAlpha = mix(0.12, 0.20, uClarity) * mix(1.0, 0.65, uDark) * (1.0 - specTop * 0.62);
  col = mix(col, darkContour, contourLine * contourAlpha);

  // 锐利极细菲涅尔顶沿镜面高光与底沿回光（宽度控制在 ~1.1px）
  float crispRim = smoothstep(1.25, 0.0, abs(d + 0.6));
  float fresnelArc = pow(edgeBand, 3.4) * (0.2 + 0.8 * specTop);
  float rimPower = (0.28 + 0.62 * uClarity + 0.72 * uFlash) * uRim;
  vec3 specCol = mix(vec3(1.0), vec3(0.90, 0.95, 1.0), uDark);
  float darkAtten = mix(1.0, 0.48, uDark);

  col += specCol * crispRim * (0.14 + 0.64 * specTop + 0.22 * specBot) * rimPower * darkAtten;
  col += specCol * fresnelArc * 0.16 * rimPower * darkAtten;

  // 左上角极轻曲面玻璃反光扫光（随形变同步移动）
  float domeGloss = exp(-dot(normRel - vec2(-0.36, -0.62), normRel - vec2(-0.36, -0.62)) * 3.8);
  col += specCol * domeGloss * (0.12 * uClarity + 0.08 * uFlash) * darkAtten;

  // 边界抗锯齿融合外部投影
  vec3 finalRgb = clamp(col, 0.0, 1.0);
  float outAlpha = max(inside, shadowAlpha);
  vec3 premulRgb = finalRgb * inside;
  vec3 composed = outAlpha > 1e-4 ? premulRgb / outAlpha : vec3(0.0);
  outColor = vec4(composed, outAlpha);
}`;

class SharedOpticalEngine {
  private glCanvas: HTMLCanvasElement | null = null;
  private gl: WebGL2RenderingContext | null = null;
  private prog: WebGLProgram | null = null;
  private texBg: WebGLTexture | null = null;
  private texLabels: WebGLTexture | null = null;
  private vao: WebGLVertexArrayObject | null = null;
  private uniforms: Record<string, WebGLUniformLocation | null> = {};
  private contextLost = false;
  private initialized = false;
  private refCount = 0;
  private onContextLostListeners = new Set<() => void>();
  public initMs = 0;

  acquire(onContextLost?: () => void): boolean {
    this.refCount++;
    if (onContextLost) {
      this.onContextLostListeners.add(onContextLost);
    }
    return this.isAvailable();
  }

  release(onContextLost?: () => void) {
    if (onContextLost) {
      this.onContextLostListeners.delete(onContextLost);
    }
    this.refCount = Math.max(0, this.refCount - 1);
    if (this.refCount === 0) {
      this.dispose();
    }
  }

  isAvailable(): boolean {
    if (this.contextLost) return false;
    if (!this.initialized) {
      this.init();
    }
    return this.gl !== null && this.prog !== null;
  }

  private createTexture(gl: WebGL2RenderingContext): WebGLTexture | null {
    const tex = gl.createTexture();
    if (!tex) return null;
    gl.bindTexture(gl.TEXTURE_2D, tex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    return tex;
  }

  private init() {
    this.initialized = true;
    if (typeof document === "undefined") return;
    const t0 = performance.now();
    const canvas = document.createElement("canvas");
    let gl: WebGL2RenderingContext | null = null;
    try {
      gl = canvas.getContext("webgl2", {
        alpha: true,
        antialias: true,
        premultipliedAlpha: false,
        preserveDrawingBuffer: false,
        powerPreference: "low-power",
      });
    } catch {
      gl = null;
    }
    if (!gl) return;

    canvas.addEventListener("webglcontextlost", (e) => {
      e.preventDefault();
      this.contextLost = true;
      for (const cb of this.onContextLostListeners) cb();
    });
    canvas.addEventListener("webglcontextrestored", () => {
      this.contextLost = false;
      this.initialized = false;
    });

    const vs = this.compile(gl, gl.VERTEX_SHADER, VERT_SRC);
    const fs = this.compile(gl, gl.FRAGMENT_SHADER, FRAG_SRC);
    if (!vs || !fs) return;

    const prog = gl.createProgram();
    if (!prog) return;
    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      gl.deleteProgram(prog);
      return;
    }

    const vao = gl.createVertexArray();
    const texBg = this.createTexture(gl);
    const texLabels = this.createTexture(gl);
    if (!vao || !texBg || !texLabels) {
      gl.deleteProgram(prog);
      return;
    }

    const names = [
      "uBg",
      "uLabels",
      "uSize",
      "uCenter",
      "uHalf",
      "uClarity",
      "uRefract",
      "uRim",
      "uFlash",
      "uDark",
      "uRestRgb",
    ];
    for (const n of names) {
      this.uniforms[n] = gl.getUniformLocation(prog, n);
    }

    this.glCanvas = canvas;
    this.gl = gl;
    this.prog = prog;
    this.vao = vao;
    this.texBg = texBg;
    this.texLabels = texLabels;
    this.initMs = Number((performance.now() - t0).toFixed(2));
  }

  private compile(gl: WebGL2RenderingContext, type: number, src: string): WebGLShader | null {
    const s = gl.createShader(type);
    if (!s) return null;
    gl.shaderSource(s, src);
    gl.compileShader(s);
    if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) {
      gl.deleteShader(s);
      return null;
    }
    return s;
  }

  uploadTextures(bgSource: HTMLCanvasElement, labelsSource: HTMLCanvasElement): boolean {
    if (!this.gl || !this.texBg || !this.texLabels || this.contextLost) return false;
    const gl = this.gl;
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, this.texBg);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, bgSource);

    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, this.texLabels);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, labelsSource);
    return true;
  }

  renderTo(targetCtx: CanvasRenderingContext2D, p: OpticalDrawParams): boolean {
    if (!this.gl || !this.glCanvas || !this.prog || !this.vao || this.contextLost) return false;
    const gl = this.gl;
    const pw = Math.max(1, Math.round(p.canvasW * p.dpr));
    const ph = Math.max(1, Math.round(p.canvasH * p.dpr));

    if (this.glCanvas.width !== pw || this.glCanvas.height !== ph) {
      this.glCanvas.width = pw;
      this.glCanvas.height = ph;
    }

    gl.viewport(0, 0, pw, ph);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.useProgram(this.prog);
    gl.bindVertexArray(this.vao);

    gl.uniform1i(this.uniforms.uBg, 0);
    gl.uniform1i(this.uniforms.uLabels, 1);
    gl.uniform2f(this.uniforms.uSize, p.canvasW, p.canvasH);
    gl.uniform2f(this.uniforms.uCenter, p.cx, p.cy);
    gl.uniform2f(this.uniforms.uHalf, p.hx, p.hy);
    gl.uniform1f(this.uniforms.uClarity, p.clarity);
    gl.uniform1f(this.uniforms.uRefract, p.refraction);
    gl.uniform1f(this.uniforms.uRim, p.rimLight);
    gl.uniform1f(this.uniforms.uFlash, p.landingFlash);
    gl.uniform1f(this.uniforms.uDark, p.isDark ? 1 : 0);
    gl.uniform3f(this.uniforms.uRestRgb, p.restRgb[0], p.restRgb[1], p.restRgb[2]);

    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);

    if (targetCtx.canvas.width !== pw || targetCtx.canvas.height !== ph) {
      targetCtx.canvas.width = pw;
      targetCtx.canvas.height = ph;
    }
    targetCtx.clearRect(0, 0, pw, ph);
    targetCtx.drawImage(this.glCanvas, 0, 0);
    return true;
  }

  private dispose() {
    if (this.gl) {
      if (this.texBg) this.gl.deleteTexture(this.texBg);
      if (this.texLabels) this.gl.deleteTexture(this.texLabels);
      if (this.vao) this.gl.deleteVertexArray(this.vao);
      if (this.prog) this.gl.deleteProgram(this.prog);
    }
    if (this.glCanvas) {
      this.glCanvas.width = 0;
      this.glCanvas.height = 0;
    }
    this.glCanvas = null;
    this.gl = null;
    this.prog = null;
    this.texBg = null;
    this.texLabels = null;
    this.vao = null;
    this.uniforms = {};
    this.initialized = false;
  }
}

export const sharedOpticalEngine = new SharedOpticalEngine();

/** 解析 CSS 颜色为 [0..1] RGB，用于向 Shader 传递与 tokens.css 严格一致的静止胶囊底色 */
export function resolveCssColorRgb(cssColor: string, fallback: [number, number, number]): [number, number, number] {
  if (typeof document === "undefined") return fallback;
  const probe = document.createElement("canvas");
  probe.width = 1;
  probe.height = 1;
  const ctx = probe.getContext("2d");
  if (!ctx) return fallback;
  ctx.fillStyle = cssColor || "#ffffff";
  ctx.fillRect(0, 0, 1, 1);
  const d = ctx.getImageData(0, 0, 1, 1).data;
  return [d[0] / 255, d[1] / 255, d[2] / 255];
}

/**
 * 分别绘制背景轨道纹理（uBg）与透明前景文字纹理（uLabels），
 * 使 WebGL2 着色器在整块玻璃飞行时能够同时折射轨道边框与标签文字，且绝不冲淡文字对比度。
 */
export function paintTabsOpticalTextures(
  bgCanvas: HTMLCanvasElement,
  labelsCanvas: HTMLCanvasElement,
  trackEl: HTMLElement,
  padX: number,
  padY: number,
  dpr: number,
): { cssW: number; cssH: number } {
  const trackRect = trackEl.getBoundingClientRect();
  const cssW = Math.max(1, Math.ceil(trackRect.width + padX * 2));
  const cssH = Math.max(1, Math.ceil(trackRect.height + padY * 2));
  const pw = Math.max(1, Math.round(cssW * dpr));
  const ph = Math.max(1, Math.round(cssH * dpr));

  for (const c of [bgCanvas, labelsCanvas]) {
    if (c.width !== pw || c.height !== ph) {
      c.width = pw;
      c.height = ph;
    }
  }

  // 1) 背景纹理 uBg：页面底色 + 轨道填充 + 轨道边框
  const bgCtx = bgCanvas.getContext("2d");
  if (bgCtx) {
    bgCtx.save();
    bgCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
    bgCtx.clearRect(0, 0, cssW, cssH);

    const pageBg = getComputedStyle(document.documentElement).getPropertyValue("--bg-color").trim() || "#fafafa";
    bgCtx.fillStyle = pageBg;
    bgCtx.fillRect(0, 0, cssW, cssH);

    const st = getComputedStyle(trackEl);
    const r = trackRect.height / 2;
    bgCtx.beginPath();
    bgCtx.roundRect(padX + 0.5, padY + 0.5, trackRect.width - 1, trackRect.height - 1, r);
    bgCtx.fillStyle = st.backgroundColor;
    bgCtx.fill();
    bgCtx.lineWidth = 1;
    bgCtx.strokeStyle = st.borderTopColor;
    bgCtx.stroke();
    bgCtx.restore();
  }

  // 2) 前景文字纹理 uLabels：纯透明底 + 4 个真实按钮文字
  // 直接读取目标语义字色（--text-main / --text-sub），避免受 CSS color transition 中间帧拖灰
  const lblCtx = labelsCanvas.getContext("2d");
  if (lblCtx) {
    lblCtx.save();
    lblCtx.setTransform(dpr, 0, 0, dpr, 0, 0);
    lblCtx.clearRect(0, 0, cssW, cssH);

    const rootStyle = getComputedStyle(document.documentElement);
    const activeColor = rootStyle.getPropertyValue("--text-main").trim() || "#202427";
    const inactiveColor = rootStyle.getPropertyValue("--text-sub").trim() || "#858b90";

    const tabs = trackEl.querySelectorAll<HTMLElement>('[role="tab"]');
    for (const tab of tabs) {
      const tr = tab.getBoundingClientRect();
      const tst = getComputedStyle(tab);
      const label = tab.textContent?.trim() || "";
      if (!label) continue;
      const isActive = tab.getAttribute("data-state") === "active" || tab.getAttribute("aria-selected") === "true";
      const weight = isActive ? "600" : tst.fontWeight;
      lblCtx.font = `${weight} ${tst.fontSize} ${tst.fontFamily}`;
      lblCtx.fillStyle = isActive ? activeColor : inactiveColor;
      lblCtx.textAlign = "center";
      lblCtx.textBaseline = "middle";
      const tx = padX + (tr.left - trackRect.left) + tr.width / 2;
      const ty = padY + (tr.top - trackRect.top) + tr.height / 2 + 0.5;
      lblCtx.fillText(label, tx, ty);
    }
    lblCtx.restore();
  }

  return { cssW, cssH };
}
