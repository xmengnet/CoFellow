// 模型菜单的纯逻辑：扁平化 + 思考档位能力判定。
//
// 与 Web 端 ChatInput 保持同一口径（否则同一模型在桌面显示滑杆、在手机显示开关）：
//   - reasoningMode 显式声明优先；
//   - 缺省时按档位回推：两档 none+enabled → toggle，单档 enabled → always，
//     其余有档位 → levels，没有档位 → none。
// 这套回推与 Go 侧 config.EffectiveReasoningMode 一致。

import type { ModelSpec, ProviderConfig } from '../api/types';

export type ReasoningMode = 'none' | 'toggle' | 'levels' | 'budget' | 'always' | '';

/** 菜单里的模型项：带上来源供应商，供切换时一起提交。 */
export interface ModelListItem extends ModelSpec {
  providerId: string;
  providerName: string;
}

/** flattenModels 过滤禁用供应商/模型，并给每个模型补上 providerId。 */
export function flattenModels(
  providers: ProviderConfig[] | null | undefined,
): ModelListItem[] {
  const out: ModelListItem[] = [];
  for (const provider of providers ?? []) {
    if (!provider || provider.disabled) continue;
    for (const model of provider.models ?? []) {
      if (!model || !model.id || model.disabled) continue;
      out.push({
        ...model,
        providerId: provider.id,
        providerName: provider.name || provider.id,
      });
    }
  }
  return out;
}

export function levelsOf(model?: ModelSpec): string[] {
  return (model?.reasoningLevels ?? []).filter((level) => Boolean(level));
}

/**
 * normalizeLevel 与 Go 侧 normalizeReasoningLevelValue 对齐。
 *
 * 供应商写法不统一（off/on、min/mid、extra-high…）。Go 在读配置时已收敛
 * 过一次，但老数据与手填配置仍可能带原始值；判定形态前必须按同一张表归一，
 * 否则 ['off','on'] 在桌面是开关、在手机被当成滑杆。
 */
function normalizeLevel(level: string): string {
  switch (level.toLowerCase().trim()) {
    case 'off':
    case 'disabled':
    case 'false':
      return 'none';
    case 'on':
    case 'true':
      return 'enabled';
    case 'min':
      return 'minimal';
    case 'mid':
    case 'default':
      return 'medium';
    case 'extra-high':
    case 'extra_high':
      return 'xhigh';
    default:
      return level.toLowerCase().trim();
  }
}

export function reasoningModeOf(model?: ModelSpec): ReasoningMode {
  if (!model) return 'none';
  const explicit = (model.reasoningMode ?? '') as ReasoningMode;
  if (explicit) return explicit;

  const levels = levelsOf(model).map(normalizeLevel);
  if (levels.length === 0) return 'none';
  const has = (value: string) => levels.includes(value);
  if (levels.length === 2 && has('none') && has('enabled')) return 'toggle';
  if (levels.length === 1 && has('enabled')) return 'always';
  return 'levels';
}

/** nextReasoningLevel 切换模型时选一个该模型支持的档位。 */
export function nextReasoningLevel(model: ModelSpec | undefined, current: string): string {
  const levels = levelsOf(model);
  if (levels.length === 0) return '';
  return levels.includes(current) ? current : levels[0];
}

/** toggleLevels 给出两态开关的关闭/开启取值；不是 toggle 形态返回 null。 */
export function toggleLevels(model?: ModelSpec): { off: string; on: string } | null {
  if (reasoningModeOf(model) !== 'toggle') return null;
  const levels = levelsOf(model);
  const off = levels.find((level) => normalizeLevel(level) === 'none');
  const on = levels.find((level) => normalizeLevel(level) === 'enabled');
  return off && on ? { off, on } : null;
}

const LEVEL_LABELS: Record<string, string> = {
  none: '关闭',
  off: '关闭',
  disabled: '关闭',
  false: '关闭',
  minimal: '极低',
  low: '低',
  medium: '中',
  high: '高',
  xhigh: '极高',
  max: '最高',
  enabled: '开启',
  on: '开启',
  true: '开启',
};

export function reasoningLabel(level: string): string {
  if (!level) return '默认';
  return LEVEL_LABELS[level.toLowerCase()] ?? level;
}
