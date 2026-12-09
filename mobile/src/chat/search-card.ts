// 搜索卡片解析已提到 shared/tool-search-card.ts（Web 端用同一份）。
//
// 此前两端各有一份实现且已经分叉：手机认 Status:/Fetched page:，
// Web 认得行内 `[title](url) - snippet` 变体。合并成超集后两边结果一致。
//
// 这里保留再导出，调用方（work-items.tsx）无需改动；hostOf 在本端坚持
// 「只要主机名」的口径（手机屏幕窄）。

import { hostOf as sharedHostOf } from '@shared/tool-search-card';

export type {
  ParsedSearch,
  SearchResultItem,
} from '@shared/tool-search-card';
export {
  hasSearchCard,
  parseSearchOutput,
  isSearchTool,
} from '@shared/tool-search-card';

/** hostOf 只取主机名：手机屏幕窄，完整 URL 会把标题挤成省略号。 */
export function hostOf(url: string): string {
  return sharedHostOf(url, false);
}
