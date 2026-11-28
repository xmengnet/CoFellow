// 伙伴头像：与桌面 display.AgentAvatar 同一套矢量造型与配色。
//
// 头像字段形如 "agent:<shape>:<color>"（shape 1..12，color 1..7）。
// 造型路径逐条移植自 lobe-mygo/pkg/display/agentshapes.go（100×100 画布），
// 配色取 desktop 的 agentColor（浅色/深色两套），静态渲染（不倾斜、不眨眼），
// 与桌面侧栏 22px 小头像的观感一致。
//
// 非预设头像（emoji/旧数据）继续按字符画；空头像回落到机器人——这两条与
// internal/ui/buddies.go 的 renderBuddyAvatar 相同。

import { StyleSheet, Text, View } from 'react-native';
import Svg, { Circle, Path } from 'react-native-svg';

import type { BuddyProfile } from '../api/types';
import type { Theme } from '../ui/theme';
import { buddyAvatarText, parseAgentAvatar } from './buddies';

type Point = { x: number; y: number };

function polygonPath(points: Point[]): string {
  let out = '';
  for (let i = 0; i < points.length; i++) {
    out += `${i === 0 ? 'M' : 'L'}${points[i].x.toFixed(2)} ${points[i].y.toFixed(2)}`;
  }
  return `${out}Z`;
}

function polarPath(radius: (angle: number) => number, steps: number): string {
  const points: Point[] = [];
  for (let i = 0; i < steps; i++) {
    const a = (i / steps) * 2 * Math.PI;
    const r = radius(a);
    points.push({ x: 50 + r * Math.cos(a), y: 50 + r * Math.sin(a) });
  }
  return polygonPath(points);
}

function signPow(v: number, e: number): number {
  return v < 0 ? -Math.pow(-v, e) : Math.pow(v, e);
}

function superellipsePath(cx: number, cy: number, a: number, b: number, n: number): string {
  const points: Point[] = [];
  for (let i = 0; i < 120; i++) {
    const t = (i / 120) * 2 * Math.PI;
    points.push({
      x: cx + a * signPow(Math.cos(t), 2 / n),
      y: cy + b * signPow(Math.sin(t), 2 / n),
    });
  }
  return polygonPath(points);
}

function facePath(): string {
  const r = 44;
  const cx = 50;
  const cy = 40.5;
  const cut = 15.5;
  const fillet = 0.24;
  const inset = 9;
  const a0 = Math.asin((cy - cut) / r);
  const at = (a: number): Point => ({ x: cx + r * Math.cos(a), y: cy - r * Math.sin(a) });
  const right = at(a0 - fillet);
  const left = at(Math.PI - a0 + fillet);
  const hx = Math.sqrt(r * r - (cy - cut) * (cy - cut));
  const f = (n: number) => n.toFixed(2);
  return (
    `M${f(cx - hx + inset)} ${f(cut)}Q${f(cx)} ${f(cut - 1.5)} ${f(cx + hx - inset)} ${f(cut)}` +
    `Q${f(cx + hx)} ${f(cut)} ${f(right.x)} ${f(right.y)}` +
    `A${r.toFixed(0)} ${r.toFixed(0)} 0 1 1 ${f(left.x)} ${f(left.y)}` +
    `Q${f(cx - hx)} ${f(cut)} ${f(cx - hx + inset)} ${f(cut)}Z`
  );
}

function bowlPath(): string {
  const n = 2.6;
  let out = 'M6 30Q6 14 22 14H78Q94 14 94 30L91 52';
  for (let i = 1; i <= 40; i++) {
    const a = (i / 40) * Math.PI;
    out += `L${(50 + 41 * signPow(Math.cos(a), 2 / n)).toFixed(2)} ${(
      52 +
      42 * Math.pow(Math.sin(a), 2 / n)
    ).toFixed(2)}`;
  }
  return `${out}L6 30Z`;
}

function cloudPath(): string {
  const circles: [number, number, number][] = [
    [34, 54, 30],
    [66, 54, 30],
    [50, 34, 27],
  ];
  const points: Point[] = [];
  for (let i = 0; i < 180; i++) {
    const a = (i / 180) * 2 * Math.PI - Math.PI / 2;
    const dx = Math.cos(a);
    const dy = Math.sin(a);
    let far = 0;
    for (const [c0, c1, c2] of circles) {
      const fx = 50 - c0;
      const fy = 50 - c1;
      const b = 2 * (fx * dx + fy * dy);
      const disc = b * b - 4 * (fx * fx + fy * fy - c2 * c2);
      if (disc >= 0) far = Math.max(far, (-b + Math.sqrt(disc)) / 2);
    }
    points.push({ x: 50 + far * dx, y: 50 + far * dy });
  }
  return polygonPath(points);
}

function hexPath(): string {
  const v: Point[] = [];
  for (let i = 0; i < 6; i++) {
    const a = Math.PI / 6 + (i * Math.PI) / 3;
    v.push({ x: 50 + 44 * Math.cos(a), y: 50 + 44 * Math.sin(a) });
  }
  const lerp = (a: Point, b: Point, t: number): Point => ({
    x: a.x + (b.x - a.x) * t,
    y: a.y + (b.y - a.y) * t,
  });
  let out = '';
  for (let i = 0; i < 6; i++) {
    const corner = v[i];
    const start = lerp(corner, v[(i + 5) % 6], 0.22);
    const end = lerp(corner, v[(i + 1) % 6], 0.22);
    out += `${i === 0 ? 'M' : 'L'}${start.x.toFixed(2)} ${start.y.toFixed(2)}Q${corner.x.toFixed(
      2,
    )} ${corner.y.toFixed(2)} ${end.x.toFixed(2)} ${end.y.toFixed(2)}`;
  }
  return `${out}Z`;
}

function ghostPath(): string {
  let out = 'M14 42A36 36 0 0 1 86 42V84';
  for (let i = 0; i < 3; i++) out += `A12 9 0 0 1 ${86 - (i + 1) * 24} 84`;
  return `${out}Z`;
}

interface ShapeSpec {
  d: () => string;
  /** 双眼间距。 */
  gap: number;
  /** 眼睛半径。 */
  eyeR: number;
  /** 眼睛中心 y。 */
  eyeY: number;
}

const shapeSpecs: Record<number, ShapeSpec> = {
  1: { d: facePath, gap: 34, eyeR: 16, eyeY: 42 },
  2: { d: bowlPath, gap: 34, eyeR: 16, eyeY: 46 },
  3: { d: cloudPath, gap: 34, eyeR: 16, eyeY: 52 },
  4: { d: () => superellipsePath(50, 50, 42, 42, 5), gap: 33, eyeR: 15.5, eyeY: 46 },
  5: { d: hexPath, gap: 27, eyeR: 12.5, eyeY: 47 },
  6: {
    d: () => 'M18 18Q18 8 28 8H72Q82 8 82 18L88 48Q90 72 50 94Q10 72 12 48Z',
    gap: 26,
    eyeR: 12,
    eyeY: 42,
  },
  7: {
    d: () => 'M30 14H70Q79 14 81 23Q87 50 93 80Q95 92 83 92H17Q5 92 7 80Q13 50 19 23Q21 14 30 14Z',
    gap: 29,
    eyeR: 13.5,
    eyeY: 52,
  },
  8: {
    d: () => polarPath((a) => 39.5 + 4.5 * Math.pow(Math.abs(Math.cos(5 * a)), 0.55), 400),
    gap: 31,
    eyeR: 14.5,
    eyeY: 48,
  },
  9: {
    d: () => polarPath((a) => 45 * (0.76 + 0.24 * Math.pow(Math.abs(Math.cos(2 * a)), 2.2)), 240),
    gap: 27,
    eyeR: 12.5,
    eyeY: 49,
  },
  10: {
    d: () => 'M36 20H64A30 30 0 0 1 64 80H36A30 30 0 0 1 36 20Z',
    gap: 34,
    eyeR: 16,
    eyeY: 49,
  },
  11: { d: ghostPath, gap: 29, eyeR: 13.5, eyeY: 46 },
  12: {
    d: () =>
      'M12 57A38 38 0 1 1 88 57A38 38 0 1 1 12 57ZM19 40L17 12Q17 6 22.5 8.5L44 21ZM56 21L77.5 8.5Q83 6 83 12L81 40Z',
    gap: 30,
    eyeR: 14,
    eyeY: 56,
  },
};

/** 造型路径是常量，算一次即可（与 Go 侧的 sync.Map 缓存同义）。 */
const bodyCache = new Map<number, string>();

function bodyPath(shape: number): { d: string; spec: ShapeSpec } {
  const spec = shapeSpecs[shape] ?? shapeSpecs[1];
  let d = bodyCache.get(shape);
  if (!d) {
    d = spec.d();
    bodyCache.set(shape, d);
  }
  return { d, spec };
}

const SCLERA = '#fff8f6';
const PUPIL = '#080808';

/** scleraPath 是「被吃掉一小口的圆」：下面用 Q 补一道浅弧，形成眼白轮廓。 */
function scleraPath(x: number, y: number, r: number): string {
  const cut = y + r * 0.74;
  const half = Math.sqrt(r * r - (r * 0.74) * (r * 0.74));
  return (
    `M${(x - half).toFixed(2)} ${cut.toFixed(2)}` +
    `A${r.toFixed(2)} ${r.toFixed(2)} 0 1 1 ${(x + half).toFixed(2)} ${cut.toFixed(2)}` +
    `Q${x.toFixed(2)} ${(cut - r * 0.2).toFixed(2)} ${(x - half).toFixed(2)} ${cut.toFixed(2)}Z`
  );
}

/**
 * agentColor 取桌面 agentColor 的同一组色板：
 * 1紫 2橙 3极客蓝 4火山 5洋红 6墨 7灰。
 */
function agentColor(theme: Theme, key: number): string {
  const pick = (light: string, dark: string) => (theme.dark ? dark : light);
  switch (key) {
    case 2:
      return pick('#f88c13', '#ff9927');
    case 3:
      return pick('#4c90ff', '#006cf3');
    case 4:
      return pick('#fb745a', '#d45132');
    case 5:
      return pick('#ef67ba', '#ce3e91');
    case 6:
      return pick('#333333', '#666666');
    case 7:
      return pick('#888888', '#aaaaaa');
    default:
      return pick('#cb6ed2', '#bd54c6');
  }
}

/**
 * BuddyAvatar 画伙伴头像：预设 token 走矢量，其它值走字符。
 *
 * size 与桌面一致：<= 24 时瞳孔占比略放大（小尺寸下不至于显得空洞）。
 */
export function BuddyAvatar({
  buddy,
  size,
  theme,
}: {
  buddy: BuddyProfile;
  size: number;
  theme: Theme;
}) {
  const preset = parseAgentAvatar(buddy.avatar);
  const text = buddyAvatarText(buddy);

  if (!preset) {
    return (
      <View
        accessibilityLabel={buddy.displayName}
        style={[
          styles.fallback,
          {
            width: size,
            height: size,
            borderRadius: size / 2,
            backgroundColor: theme.fillSecondary,
          },
        ]}
      >
        <Text style={{ fontSize: Math.max(12, Math.round(size * 0.5)) }}>{text}</Text>
      </View>
    );
  }

  const { d, spec } = bodyPath(preset.shape);
  const unit = spec.eyeR / 14.5;
  const ratio = size <= 24 ? 0.5 : 0.6;
  const xs = [50 - spec.gap / 2, 50 + spec.gap / 2];
  // AgentIdle 的静态视线：轻微向下看（桌面 stillGaze.AgentIdle = {0, 1.6}）。
  const gazeX = 0;
  const gazeY = 1.6;

  return (
    <Svg
      width={size}
      height={size}
      viewBox="0 0 100 100"
      accessibilityRole="image"
      accessibilityLabel={buddy.displayName}
    >
      <Path d={d} fill={agentColor(theme, preset.color)} />
      {xs.map((x) => (
        <Path key={`s${x}`} d={scleraPath(x, spec.eyeY, spec.eyeR)} fill={SCLERA} />
      ))}
      {xs.map((x) => (
        <Circle
          key={`p${x}`}
          cx={x + gazeX * unit}
          cy={spec.eyeY + gazeY * unit}
          r={spec.eyeR * ratio}
          fill={PUPIL}
        />
      ))}
    </Svg>
  );
}

const styles = StyleSheet.create({
  fallback: { alignItems: 'center', justifyContent: 'center' },
});
