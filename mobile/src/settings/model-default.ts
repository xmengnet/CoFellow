// 全局默认模型页的纯逻辑。

import type { ModelSpec, ProviderConfig } from '../api/types';
import { levelsOf, toggleLevels } from '../chat/models';

export interface SelectedModel {
  provider: ProviderConfig;
  model: ModelSpec;
}

/**
 * defaultReasoningLevel 选新模型时的初始档位。
 *
 * - toggle 形态默认「开启」而不是第一个（通常是 off）；
 * - 其余形态用模型自己声明的第一档（目录按从弱到强排序）。
 */
export function defaultReasoningLevel(model?: ModelSpec): string {
  const levels = levelsOf(model);
  if (levels.length === 0) return '';
  const toggle = toggleLevels(model);
  if (toggle) return toggle.on;
  return levels[0];
}

/** findSelectedModel 在供应商目录里定位全局选择对应的模型。 */
export function findSelectedModel(
  providers: ProviderConfig[] | null | undefined,
  providerId: string,
  modelId: string,
): SelectedModel | null {
  for (const provider of providers ?? []) {
    if (providerId && provider.id !== providerId) continue;
    for (const model of provider.models ?? []) {
      if (model.id === modelId) return { provider, model };
    }
  }
  return null;
}

/** modelDisplayName 优先展示人读名，没有时回落到 id。 */
export function modelDisplayName(model?: ModelSpec, fallback = ''): string {
  return model?.name || model?.id || fallback;
}
