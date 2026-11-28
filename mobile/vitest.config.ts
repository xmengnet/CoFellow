import { defineConfig } from 'vitest/config';

// 只测纯逻辑（契约解析、事件归约）。React Native 组件不在 vitest 里跑：
// 那需要 jest-expo 与 RN 的 Jest preset，属于 M5 的测试基建。
export default defineConfig({
  test: {
    include: ['src/**/*.test.ts'],
    environment: 'node',
  },
});
