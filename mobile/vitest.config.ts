import { defineConfig } from 'vitest/config';
import path from 'node:path';

// 只测纯逻辑（契约解析、事件归约）。React Native 组件不在 vitest 里跑：
// 那需要 jest-expo 与 RN 的 Jest preset，属于 M5 的测试基建。
//
// shared/ 的用例（流式归约、三级折叠、diff 解析）也在这里跑：它们是两端的
// 共享内核，必须由同一套断言守住。
export default defineConfig({
  resolve: {
    alias: {
      '@shared': path.resolve(__dirname, '../shared'),
    },
  },
  test: {
    include: ['src/**/*.test.ts', '../shared/**/*.test.ts'],
    environment: 'node',
  },
});
