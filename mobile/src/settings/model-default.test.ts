import { describe, expect, it } from 'vitest';

import type { ProviderConfig } from '../api/types';
import { defaultReasoningLevel, findSelectedModel, modelDisplayName } from './model-default';

const providers: ProviderConfig[] = [
  {
    id: 'magpie',
    name: 'Magpie',
    models: [
      { id: 'levels', name: 'Levels', reasoningLevels: ['low', 'medium', 'high'] },
      { id: 'toggle', name: 'Toggle', reasoningLevels: ['off', 'on'] },
      { id: 'plain' },
    ],
  },
];

describe('defaultReasoningLevel', () => {
  it('普通档位取第一档，toggle 默认开启', () => {
    expect(defaultReasoningLevel(providers[0].models?.[0])).toBe('low');
    expect(defaultReasoningLevel(providers[0].models?.[1])).toBe('on');
    expect(defaultReasoningLevel(providers[0].models?.[2])).toBe('');
    expect(defaultReasoningLevel(undefined)).toBe('');
  });
});

describe('findSelectedModel', () => {
  it('按 provider + model 定位，provider 为空时按 model 搜索', () => {
    expect(findSelectedModel(providers, 'magpie', 'toggle')?.model.name).toBe('Toggle');
    expect(findSelectedModel(providers, '', 'plain')?.provider.id).toBe('magpie');
    expect(findSelectedModel(providers, 'other', 'plain')).toBeNull();
    expect(findSelectedModel(null, 'magpie', 'plain')).toBeNull();
  });
});

describe('modelDisplayName', () => {
  it('优先名称，其次 id，最后兜底', () => {
    expect(modelDisplayName({ id: 'm', name: 'Model' })).toBe('Model');
    expect(modelDisplayName({ id: 'm' })).toBe('m');
    expect(modelDisplayName(undefined, '未选择')).toBe('未选择');
  });
});
