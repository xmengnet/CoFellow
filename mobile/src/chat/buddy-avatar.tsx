// 伙伴头像：与桌面 display.AgentAvatar 同一套矢量造型与配色。
//
// 头像字段形如 "agent:<shape>:<color>"（shape 1..12，color 1..7）。
// 造型路径逐条移植自 lobe-mygo/pkg/display/agentshapes.go（100×100 画布），
// 配色取 desktop 的 agentColor（浅色/深色两套）。
//
// 渲染与桌面同源的动效：idle 呼吸/眨眼/换视线，thinking 上下浮动 + 思考气泡，
// waiting 左右摆，done 开心眼 + 小跳；暂停传 animated=false 即可静止。
//
// 非预设头像（emoji/旧数据）继续按字符画；空头像回落到机器人——这两条与
// internal/ui/buddies.go 的 renderBuddyAvatarSized 相同。

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Animated, Easing, Image, StyleSheet, Text, View } from 'react-native';
import Svg, { Circle, ClipPath, Defs, G, Path, SvgXml } from 'react-native-svg';

import type { BuddyProfile } from '../api/types';
import type { Theme } from '../ui/theme';
import { mascotSvg } from './mascot-assets';
import { buddyAvatarImage, buddyAvatarText, parseAgentAvatar, parseMascot } from './buddies';

export type BuddyAvatarState = 'idle' | 'thinking' | 'waiting' | 'done';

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

const THOUGHT_DOTS: Array<[number, number, number]> = [
  [0, 8, 8.5],
  [12, 2, 6.5],
  [20, -5, 4.5],
];

function happyEyePath(x: number, y: number, radius: number): string {
  const k = radius / 14.5;
  return `M${x - 9.5 * k} ${y + 4 * k}Q${x} ${y - 10 * k} ${x + 9.5 * k} ${y + 4 * k}`;
}

let avatarSeq = 0;

/**
 * BuddyAvatar 画伙伴头像：预设 token 走矢量，其它值走字符。
 *
 * size 与桌面一致：<= 24 时瞳孔占比略放大（小尺寸下不至于显得空洞）。
 * state/animated 与桌面 AgentAvatar 对齐：idle 呼吸、thinking 浮动 + 气泡、
 * waiting 摆动、done 开心眼 + 小跳；列表整行已有无障碍文案时 accessible=false。
 */
export function BuddyAvatar({
  buddy,
  size,
  theme,
  state = 'idle',
  animated = true,
  accessible = true,
}: {
  buddy: BuddyProfile;
  size: number;
  theme: Theme;
  state?: BuddyAvatarState;
  animated?: boolean;
  accessible?: boolean;
}) {
  const mascot = parseMascot(buddy.avatar);
  const preset = parseAgentAvatar(buddy.avatar);
  const image = buddyAvatarImage(buddy.avatar);
  const text = buddyAvatarText(buddy);
  const uid = useMemo(() => `buddy-avatar-${++avatarSeq}`, []);
  const body = useRef(new Animated.Value(0)).current;
  const blinkTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [blink, setBlink] = useState(false);
  const [gaze, setGaze] = useState({ x: 0, y: 1.6 });
  const [thoughtTick, setThoughtTick] = useState(0);

  useEffect(() => {
    body.stopAnimation();
    body.setValue(0);
    if (!animated || !preset) return;
    const timing = (toValue: number, duration: number) =>
      Animated.timing(body, {
        toValue,
        duration,
        easing: Easing.inOut(Easing.quad),
        useNativeDriver: true,
      });
    let loop: Animated.CompositeAnimation;
    switch (state) {
      case 'thinking':
        loop = Animated.loop(Animated.sequence([timing(1, 750), timing(0, 750)]));
        break;
      case 'waiting':
        loop = Animated.loop(Animated.sequence([timing(1, 1500), timing(0, 1500)]));
        break;
      case 'done':
        loop = Animated.loop(Animated.sequence([Animated.delay(2200), timing(1, 160), timing(0, 300)]));
        break;
      default:
        loop = Animated.loop(Animated.sequence([timing(1, 1500), timing(0, 1500)]));
        break;
    }
    loop.start();
    return () => loop.stop();
  }, [animated, body, preset, state]);

  useEffect(() => {
    if (!animated || !preset || state === 'done') {
      setGaze({ x: 0, y: 1.6 });
      setBlink(false);
      return;
    }
    let tick = 0;
    const timer = setInterval(() => {
      tick += 1;
      setThoughtTick(tick % 3);
      if (state === 'thinking') {
        setGaze(tick % 2 === 0 ? { x: 1.8, y: -3.1 } : { x: -1, y: -3.4 });
      } else if (state === 'waiting') {
        setGaze({ x: 0, y: 1.4 });
      } else {
        const gazes = [
          { x: 0, y: 1.6 },
          { x: -3, y: 1 },
          { x: 3, y: 0.6 },
          { x: 0, y: 1.6 },
        ];
        setGaze(gazes[tick % gazes.length]);
      }
      if (tick % 5 === 0) {
        setBlink(true);
        if (blinkTimer.current) clearTimeout(blinkTimer.current);
        blinkTimer.current = setTimeout(() => setBlink(false), 130);
      }
    }, 900);
    return () => {
      clearInterval(timer);
      if (blinkTimer.current) clearTimeout(blinkTimer.current);
    };
  }, [animated, preset, state]);

  // mascot（官方吉祥物）：整张 SVG 插画 + 整体姿态动效。
  // 与 agent 预设不同，表情已经画在图里，所以状态决定「选哪张图」。
  if (mascot) {
    return (
      <MascotView
        palette={mascot.palette}
        state={state}
        tokenState={mascot.state}
        size={size}
        animated={animated}
        accessible={accessible}
        label={accessible ? buddy.displayName : undefined}
      />
    );
  }

  // 自定义头像是一张静态图：不做呼吸/眨眼动画，保留统一的圆形裁切。
  if (image) {
    return (
      <Image
        accessible={accessible}
        accessibilityLabel={accessible ? buddy.displayName : undefined}
        source={{ uri: image }}
        style={{
          width: size,
          height: size,
          borderRadius: size / 2,
          backgroundColor: theme.fillSecondary,
        }}
      />
    );
  }

  if (!preset) {
    return (
      <View
        accessible={accessible}
        accessibilityLabel={accessible ? buddy.displayName : undefined}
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
        <Text style={{ fontSize: Math.max(12, Math.round(size * 0.5)), color: theme.text }}>
          {text}
        </Text>
      </View>
    );
  }

  const { d, spec } = bodyPath(preset.shape);
  const unit = spec.eyeR / 14.5;
  const ratio = size <= 24 ? 0.5 : 0.6;
  const xs = [50 - spec.gap / 2, 50 + spec.gap / 2];
  const thoughtX = preset.shape === 12 ? 48 : 70;
  const thoughtY = preset.shape === 12 ? 0 : 2;
  const thoughtFlip = preset.shape === 12;
  const eyeTransform = `translate(50 ${spec.eyeY}) scale(1 ${blink ? 0.08 : 1}) translate(-50 -${spec.eyeY})`;
  const scaleX = body.interpolate({
    inputRange: [0, 1],
    outputRange: [1, state === 'done' ? 1.04 : state === 'idle' ? 1.015 : 1],
  });
  const scaleY = body.interpolate({
    inputRange: [0, 1],
    outputRange: [1, state === 'done' ? 0.95 : state === 'idle' ? 0.982 : 1],
  });
  const translateY = body.interpolate({
    inputRange: [0, 1],
    outputRange: [0, state === 'thinking' ? -2 : state === 'done' ? -4 : 0],
  });
  const rotate = body.interpolate({
    inputRange: [0, 1],
    outputRange: ['0deg', state === 'waiting' ? '4deg' : '0deg'],
  });

  return (
    <Animated.View
      accessible={accessible}
      accessibilityLabel={accessible ? buddy.displayName : undefined}
      style={{
        width: size,
        height: size,
        transform: [{ translateY }, { scaleX }, { scaleY }, { rotate }],
      }}
    >
      <Svg width={size} height={size} viewBox="0 0 100 100">
        <Defs>
          {xs.map((x, i) => (
            <ClipPath id={`${uid}-eye-${i}`} key={i}>
              <Path d={scleraPath(x, spec.eyeY, spec.eyeR)} />
            </ClipPath>
          ))}
        </Defs>
        <Path d={d} fill={agentColor(theme, preset.color)} />
        {state === 'thinking'
          ? THOUGHT_DOTS.map(([dx, dy, r], i) => (
              <Circle
                key={i}
                cx={thoughtX + dx * (thoughtFlip ? -1 : 1)}
                cy={thoughtY + dy}
                r={r}
                fill={agentColor(theme, preset.color)}
                opacity={0.55 + ((thoughtTick + i) % 3) * 0.15}
                stroke={theme.container}
                strokeWidth={preset.shape === 12 ? 0 : 2}
              />
            ))
          : null}
        {state === 'done' ? (
          <G fill="none" stroke={SCLERA} strokeWidth={6.5 * unit} strokeLinecap="round">
            <Path d={happyEyePath(xs[0], spec.eyeY, spec.eyeR)} />
            <Path d={happyEyePath(xs[1], spec.eyeY, spec.eyeR)} />
          </G>
        ) : (
          <G transform={eyeTransform}>
            {xs.map((x, i) => (
              <React.Fragment key={i}>
                <Path d={scleraPath(x, spec.eyeY, spec.eyeR)} fill={SCLERA} />
                <G clipPath={`url(#${uid}-eye-${i})`}>
                  <Circle
                    cx={x + gaze.x * unit}
                    cy={spec.eyeY + gaze.y * unit}
                    r={spec.eyeR * ratio}
                    fill={PUPIL}
                  />
                </G>
              </React.Fragment>
            ))}
          </G>
        )}
      </Svg>
    </Animated.View>
  );
}

/** Mascot 各状态的动效节奏，与桌面 internal/ui/buddy_mascot_avatar.go 对齐。 */
const MASCOT_ANIMATION: Record<
  string,
  { duration: number; translateY: number; scale: number; delay: number }
> = {
  idle: { duration: 1600, translateY: 1, scale: 0.01, delay: 0 },
  work: { duration: 450, translateY: 0.6, scale: 0.008, delay: 0 },
  think: { duration: 800, translateY: 2.2, scale: 0, delay: 0 },
  wow: { duration: 300, translateY: 1.5, scale: 0.05, delay: 0 },
  happy: { duration: 700, translateY: 5, scale: 0.04, delay: 0 },
  sleep: { duration: 2100, translateY: 1.5, scale: 0.012, delay: 0 },
};

/** mascotStateFor 把 AgentAvatar 的状态映射成 mascot 表情。 */
function mascotStateFor(tokenState: string, agentState: BuddyAvatarState): string {
  // token 写了具体状态（不是 idle）就尊重它。
  if (tokenState && tokenState !== 'idle') return tokenState;
  switch (agentState) {
    case 'thinking':
      return 'work';
    case 'done':
      return 'happy';
    default:
      return 'idle';
  }
}

/**
 * MascotView 画官方吉祥物：一张 SVG 插画 + 整体呼吸/浮动动效。
 *
 * 与 agent 预设的实现思路不同：mascot 的表情画在 SVG 里，所以状态切换
 * 是换图而不是换眼睛；动效只动整体（translateY + scale），不做眨眼/瞳孔。
 */
function MascotView({
  palette,
  state,
  tokenState,
  size,
  animated,
  accessible,
  label,
}: {
  palette: number;
  state: BuddyAvatarState;
  tokenState: string;
  size: number;
  animated: boolean;
  accessible: boolean;
  label?: string;
}) {
  const effective = mascotStateFor(tokenState, state);
  const svg = mascotSvg(palette as 1 | 2 | 3 | 4 | 5, effective as never) ?? mascotSvg(1, 'idle');
  const pulse = useRef(new Animated.Value(0)).current;
  const spec = MASCOT_ANIMATION[effective] ?? MASCOT_ANIMATION.idle;

  useEffect(() => {
    pulse.stopAnimation();
    pulse.setValue(0);
    if (!animated || !svg) return;
    const loop = Animated.loop(
      Animated.sequence([
        Animated.timing(pulse, {
          toValue: 1,
          duration: spec.duration,
          easing: Easing.inOut(Easing.quad),
          useNativeDriver: true,
        }),
        Animated.timing(pulse, {
          toValue: 0,
          duration: spec.duration,
          easing: Easing.inOut(Easing.quad),
          useNativeDriver: true,
        }),
      ]),
    );
    loop.start();
    return () => loop.stop();
  }, [animated, pulse, spec.duration, svg]);

  const translateY = pulse.interpolate({
    inputRange: [0, 1],
    outputRange: [0, -spec.translateY],
  });
  const scale = pulse.interpolate({
    inputRange: [0, 1],
    outputRange: [1, 1 + spec.scale],
  });

  if (!svg) {
    return <View style={{ width: size, height: size }} />;
  }

  return (
    <Animated.View
      accessible={accessible}
      accessibilityLabel={label}
      style={{ width: size, height: size, transform: [{ translateY }, { scale }] }}
    >
      <SvgXml xml={svg} width={size} height={size} />
    </Animated.View>
  );
}

const styles = StyleSheet.create({
  fallback: { alignItems: 'center', justifyContent: 'center' },
});
