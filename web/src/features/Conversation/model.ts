import { assetUrl } from '../../lib/basePath';
import {
  buildHistory,
  formatWorkDuration,
  rowParts,
  type RowPart,
  type ToolView,
} from '@shared/history';
import { mergeLiveIntoHistory, streamRows, type StreamState } from '@shared/stream';
import type { HistoryRow } from '@shared/history';
import type { ContentImage } from '@shared/contract';
import type { ModelMessage, ToolArtifact, ToolStepItem } from '../../types';

export type { HistoryRow, RowPart, ToolView };
export { formatWorkDuration, rowParts };

/**
 * 模型直出图片的浏览器地址。
 *
 * assistant 消息的 Artifacts 里只有主机绝对路径，浏览器取不到；
 * 必须走 /api/artifacts/{session}/{generated}/{artifactID}（见 Go 侧
 * handlers_artifacts.go）。会话 ID 缺失时宁可不展示，也不拼一个必然 404 的地址。
 */
export function generatedImageSources(
  sessionId: string | undefined,
  artifacts: ToolArtifact[] | undefined
): string[] {
  if (!sessionId || !artifacts) return [];
  const out: string[] = [];
  for (const artifact of artifacts) {
    if (artifact.kind !== 'image' || !artifact.id) continue;
    out.push(
      assetUrl(
        `/api/artifacts/${encodeURIComponent(sessionId)}/generated/${encodeURIComponent(artifact.id)}`
      )
    );
  }
  return out;
}

/**
 * buildChatRows 产出「历史行 + 当前轮的流式行」，渲染层按顺序直接画。
 *
 * 数据与派生全部来自 @shared/history 与 @shared/stream（手机端同一份实现）：
 *   - 行切分、内部提示过滤、工具结果回填、工时近似都在 buildHistory 里；
 *   - 片段顺序（思考 / 正文 / 工具交错）由 parts 保留，不再按类型分桶重排。
 *
 * 轮次进行中快照可能已经包含当前轮的前几步（10s 检查点落盘）：最后一条历史
 * 助手行与流式活动行是同一轮，必须合并，否则同一轮会出现「已工作 N 秒」+
 * 操作按钮 + 「工作中 M 秒」两段。
 */
export function buildChatRows(
  messages: ModelMessage[],
  stream: StreamState,
  running?: boolean,
  lastTurnId?: string
): HistoryRow[] {
  const historyRows = buildHistory(messages as never);
  const liveRows = streamRows(stream);
  const liveRow = liveRows.find((row) => row.streaming) ?? null;
  const sameTurn = Boolean(
    liveRow && running && stream.turnId && lastTurnId === stream.turnId
  );
  const merged = sameTurn
    ? mergeLiveIntoHistory(historyRows, liveRow, messages as never)
    : { history: historyRows, live: liveRow };
  const settledOthers = liveRows.filter((row) => row !== liveRow);
  return [
    ...merged.history,
    ...settledOthers,
    ...(merged.live ? [merged.live] : []),
  ];
}

/** toolStepOf 把 shared 的工具视图转成渲染组件的入参。 */
export function toolStepOf(tool: ToolView): ToolStepItem {
  const status: ToolStepItem['status'] =
    tool.status === 'running'
      ? 'running'
      : tool.status === 'error' || tool.isError
        ? 'error'
        : 'success';
  return {
    id: tool.callId,
    name: tool.name,
    // shared 侧 input 统一是 JSON 字符串；渲染组件按对象取参数
    // （如联网搜索卡的 query、读网页卡的 url），这里解回对象。
    input: parseToolInput(tool.input),
    output: tool.isError ? undefined : tool.output || undefined,
    err: tool.isError ? tool.output || '执行失败' : undefined,
    status,
    durationMs: tool.durationMs,
  };
}

function parseToolInput(input: string): unknown {
  if (!input) return null;
  try {
    return JSON.parse(input);
  } catch {
    // 不是 JSON（例如 bash 的历史参数就是裸命令串）：原样交出去，
    // 渲染组件的 readParam 会按字符串处理。
    return input;
  }
}

/** userImages 返回用户消息里可直接 <img src> 的图片地址。 */
export function userImages(images?: ContentImage[]): string[] {
  if (!images?.length) return [];
  return images.map((image) => image.uri).filter(Boolean);
}

/** workDurationText 是折叠标题里的工时文案；缺失时与旧版一致显示「几秒」。 */
export function workDurationText(durationMs?: number): string {
  return formatWorkDuration(durationMs) || '几秒';
}
