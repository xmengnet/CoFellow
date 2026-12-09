// Git 图谱的泳道布局已提到 shared/git-graph.ts（Web 端读同一份）。
//
// 这份移植与 Go 端 pkg/gitgraph 的 layout.go 是同一套算法；搬到 shared
// 之后两端用同一份，不会再出现「改一边忘了另一边」的泳道漂移。
//
// 这里保留再导出，调用方（git-graph-sheet.tsx）无需改动。

export {
  buildGraph,
  defaultGraphStyle,
  laneColor,
  layoutGraph,
  relatedTo,
  shortHash,
} from '@shared/git-graph';
export type {
  GraphCommit,
  GraphLayout,
  GraphLine,
  GraphPixels,
  GraphPoint,
  GraphRef,
  GraphRefKind,
  GraphStyle,
  PixelLine,
} from '@shared/git-graph';
