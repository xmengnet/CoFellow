// 输入框触发规则已提到 shared/composer-trigger.ts（Web 端要做同一个提词器）。
// 与 Go 侧 internal/composer 同一套语义，JS 这份按码点扫描、对外给 UTF-16 下标。
//
// 这里保留再导出，调用方无需改动。

export {
  applyCandidate,
  isSessionRef,
  scanTokens,
  tailLength,
  textScore,
  tokenAt,
} from '@shared/composer-trigger';
export type { ComposerSpan, ComposerToken, TriggerKind } from '@shared/composer-trigger';
