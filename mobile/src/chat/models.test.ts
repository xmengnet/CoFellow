// 模型菜单的纯逻辑：扁平化、思考档位能力判定。
//
// 这些规则与 Web 端 ChatInput 的口径必须一致，否则同一模型会在桌面端显示滑杆、
// 在手机上显示开关。判定回推逻辑与 Go 侧 config.EffectiveReasoningMode 对齐。

import { describe, expect, it } from 'vitest';

import {
  flattenModels,
  nextReasoningLevel,
  reasoningLabel,
  reasoningModeOf,
  toggleLevels,
} from './models';
import type { ProviderConfig } from '../api/types';

const providers: ProviderConfig[] = [
  {
    id: 'magpie',
    name: 'Magpie',
    models: [
      { id: 'auto/deepseek', name: 'DeepSeek', reasoningLevels: ['low', 'high', 'max'] },
      { id: 'off/model', disabled: true },
    ],
  },
  {
    id: 'disabled-provider',
    name: 'Disabled',
    disabled: true,
    models: [{ id: 'x' }],
  },
  {
    id: 'anthropic',
    name: 'Anthropic',
    models: [{ id: 'claude', reasoningMode: 'budget', reasoningLevels: [] }],
  },
];

describe('flattenModels', () => {
  it('扁平化时带上 providerId / providerName，并过滤禁用的供应商与模型', () => {
    const list = flattenModels(providers);
    expect(list.map((m) => `${m.providerId}:${m.id}`)).toEqual([
      'magpie:auto/deepseek',
      'anthropic:claude',
    ]);
    expect(list[0].providerName).toBe('Magpie');
  });

  it('跳过空 id，null/undefined 输入返回空数组', () => {
    expect(flattenModels(null)).toEqual([]);
    expect(
      flattenModels([{ id: 'p', name: 'P', models: [{ id: '' }, { id: 'ok' }] }]).map((m) => m.id),
    ).toEqual(['ok']);
  });
});

describe('reasoningModeOf', () => {
  it('显式 reasoningMode 优先', () => {
    expect(reasoningModeOf({ id: 'm', reasoningMode: 'budget', reasoningLevels: ['low'] })).toBe(
      'budget',
    );
  });

  it('没有档位 → none', () => {
    expect(reasoningModeOf({ id: 'm' })).toBe('none');
    expect(reasoningModeOf(undefined)).toBe('none');
  });

  it('none + enabled 两档 → toggle', () => {
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['none', 'enabled'] })).toBe('toggle');
  });

  it('只有 enabled 一档 → always', () => {
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['enabled'] })).toBe('always');
  });

  it('其余多档 → levels', () => {
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['low', 'high', 'max'] })).toBe('levels');
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['low', 'medium'] })).toBe('levels');
  });

  it('off/on 与 disabled/true 是 toggle 的同义写法（与 Go 归一化一致）', () => {
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['off', 'on'] })).toBe('toggle');
    expect(reasoningModeOf({ id: 'm', reasoningLevels: ['disabled', 'true'] })).toBe('toggle');
  });
});

describe('nextReasoningLevel', () => {
  it('当前档位仍受支持就保留', () => {
    expect(nextReasoningLevel({ id: 'm', reasoningLevels: ['low', 'max'] }, 'max')).toBe('max');
  });

  it('不支持时回落到第一个声明档位', () => {
    expect(nextReasoningLevel({ id: 'm', reasoningLevels: ['low', 'max'] }, 'medium')).toBe('low');
  });

  it('没有档位时返回空串（请求里不带 reasoningLevel）', () => {
    expect(nextReasoningLevel({ id: 'm' }, 'max')).toBe('');
    expect(nextReasoningLevel({ id: 'm', reasoningLevels: [] }, '')).toBe('');
  });
});

describe('toggleLevels', () => {
  it('分离关闭与开启取值', () => {
    expect(toggleLevels({ id: 'm', reasoningLevels: ['none', 'enabled'] })).toEqual({
      off: 'none',
      on: 'enabled',
    });
  });

  it('on/off 同义写法也识别', () => {
    expect(toggleLevels({ id: 'm', reasoningLevels: ['off', 'on'] })).toEqual({ off: 'off', on: 'on' });
  });

  it('不是两档时返回 null', () => {
    expect(toggleLevels({ id: 'm', reasoningLevels: ['low', 'high', 'max'] })).toBeNull();
  });
});

describe('reasoningLabel', () => {
  it('常见档位给中文标签', () => {
    expect(reasoningLabel('none')).toBe('关闭');
    expect(reasoningLabel('minimal')).toBe('极低');
    expect(reasoningLabel('low')).toBe('低');
    expect(reasoningLabel('medium')).toBe('中');
    expect(reasoningLabel('high')).toBe('高');
    expect(reasoningLabel('max')).toBe('最高');
    expect(reasoningLabel('enabled')).toBe('开启');
  });

  it('未知档位原样显示，空串显示「默认」', () => {
    expect(reasoningLabel('ultra')).toBe('ultra');
    expect(reasoningLabel('')).toBe('默认');
  });
});
