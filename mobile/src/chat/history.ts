// 历史消息 → 渲染行。
//
// 后端的存储形态与渲染需要的形态不同：
//   - 一轮对话由「user → 若干 assistant/tool 消息」组成，assistant 的正文在
//     content、思考在 reasoning、工具调用在 toolCalls，工具结果单独存成
//     role=tool 的消息靠 toolCallId 配对；
// 手机要画的是「一个提问 + 一条助手回合」：回合内中间旁白、思考、工具都收进
// 「已工作 N 秒」折叠区，只有最后一段正文常驻展开（对齐桌面端语义）。
//
// 这是纯函数：聚合、配对、内部提示过滤都能用单测钉住，渲染层不再各算一遍。

import {
  contentImages,
  contentToText,
  messageAttachments,
  messageText,
  toolInputText,
  type ContentImage,
  type Message,
  type MessageAttachment,
  type ToolArtifact,
} from '../api/types';

export interface ToolView {
  callId: string;
  name: string;
  /** 参数（JSON 字符串，展示用）。 */
  input: string;
  /** 结果正文；空串表示还没有结果（仍在跑或历史里缺失）。 */
  output: string;
  /** 工具没有输出但有错误结果。 */
  isError: boolean;
  /** 工具产出的截图/文件（历史 role=tool 消息上的 artifacts）。 */
  artifacts?: ToolArtifact[];
  /**
   * 流式事件给出的真实状态。历史消息里没有结构化状态，保持 undefined，
   * 由渲染层按「有没有输出」推断。
   */
  status?: 'running' | 'done' | 'error';
}

export interface HistoryRow {
  kind: 'user' | 'assistant';
  key: string;
  /** 常驻正文（助手回合的最后一段文本；用户消息的展示原文）。 */
  text: string;
  /** 折叠区里的中途旁白（同一回合内较早的 assistant 文本）。 */
  processText?: string;
  /** 折叠区里的思考过程（多步思考按到达顺序拼接）。 */
  reasoning?: string;
  /** 折叠区里的工具卡（按调用顺序）。 */
  tools?: ToolView[];
  /** 消息里的图片块（视觉结果、工具回灌）；用户附件见 attachments。 */
  images?: ContentImage[];
  /** 用户消息附带的图片/文件（图片带 dataUrl，文件只有名称与类型）。 */
  attachments?: MessageAttachment[];
  /** 运行中插话的临时气泡：不落盘，轮次结束后移除。 */
  steered?: boolean;
  /** 本轮工时（毫秒），来自 assistant 消息的 durationMs。 */
  durationMs?: number;
  /**
   * 这一行的时间（ISO 字符串）。
   * 用户行取提问时间；助手行取回合里最后一条 assistant 的完成时间，
   * 与桌面「完成时间」同口径。
   */
  createdAt?: string;
  /** 该行对应消息在 session.messages 里的起点，编辑/删除用。 */
  sourceIndex?: number;
  /**
   * 助手回合在 session.messages 里的最后一条下标（含工具结果），分支用。
   *
   * 与 sourceIndex 的区别：sourceIndex 指向回合起点，截断/删除要从这里切；
   * 分支要「复制到本轮结束」，必须用回合末尾，否则会切在工具调用中间。
   */
  endIndex?: number;
  /** 流式活动行（尚未落盘）：没有操作栏，折叠区默认展开。 */
  streaming?: boolean;
}

/**
 * 模型专用提示：内核把它们持久化成 user 消息（为了让下一轮模型看到），
 * 但它们不是用户输入，不能画成右侧气泡，也不能打断助手回合的聚合。
 *
 * - `[System Note: …]`：工具公告、步数提醒、Hook 上下文、压缩说明；
 * - `<system-reminder>…`：辅助对话边界等；
 * - `[Request interrupted by user]`：中断标记（桌面端同样不渲染）。
 */
const INTERNAL_USER_PREFIXES = [
  '[System Note:',
  '<system-reminder>',
  '[Request interrupted by user]',
];

export function isInternalUserMessage(message: Message): boolean {
  if (message.role !== 'user') return false;
  if (message.synthetic) return true;
  const text = contentToText(message.content).trimStart();
  return INTERNAL_USER_PREFIXES.some((prefix) => text.startsWith(prefix));
}

function hasContent(row: HistoryRow): boolean {
  return Boolean(
    row.text ||
      row.processText ||
      row.reasoning ||
      row.tools?.length ||
      row.images?.length ||
      row.attachments?.length,
  );
}

/**
 * buildHistory 把消息数组折成可渲染的行：用户消息一行；其后的 assistant/tool
 * 消息聚合成一个助手回合（折叠过程 + 常驻最后正文）。
 */
export function buildHistory(messages: Message[]): HistoryRow[] {
  const rows: HistoryRow[] = [];
  // callId → 该工具卡所在行，供后续 role=tool 回填。
  const toolsByCall = new Map<string, ToolView>();
  let current: HistoryRow | null = null;
  // 回合工时：持久化消息没有 DurationMs，用「最后一条 assistant 的 createdAt
  // 减去提问的 createdAt」近似（桌面端读的是 turn usages，快照里没有）。
  let turnStartedAt: number | null = null;
  let lastReplyAt: number | null = null;

  const flush = () => {
    if (current) {
      if (!current.durationMs && turnStartedAt != null && lastReplyAt != null) {
        const approx = lastReplyAt - turnStartedAt;
        if (approx > 0) current.durationMs = approx;
      }
      if (hasContent(current)) rows.push(current);
    }
    current = null;
    turnStartedAt = null;
    lastReplyAt = null;
  };

  for (let i = 0; i < messages.length; i++) {
    const m = messages[i];

    if (m.role === 'user') {
      if (isInternalUserMessage(m)) continue; // 内部提示不切开回合
      flush();
      const text = messageText(m);
      const attachments = messageAttachments(m);
      if (!text && attachments.length === 0) continue;
      rows.push({
        kind: 'user',
        key: m.id ?? `u${i}`,
        text,
        attachments: attachments.length ? attachments : undefined,
        sourceIndex: i,
        createdAt: m.createdAt,
      });
      const started = m.createdAt ? Date.parse(m.createdAt) : NaN;
      turnStartedAt = Number.isFinite(started) ? started : null;
      continue;
    }

    if (m.role === 'assistant') {
      if (!current) {
        current = {
          kind: 'assistant',
          key: m.id ?? `a${i}`,
          text: '',
          sourceIndex: i,
        };
      }
      // 分支要复制到本轮结束：每遇到一条 assistant/tool 都推进回合末尾。
      current.endIndex = i;
      // 完成时间总是取最后一条 assistant 的 createdAt。
      if (m.createdAt) current.createdAt = m.createdAt;
      const text = contentToText(m.content);
      if (text.trim()) {
        // 同回合内更早的正文是「过程旁白」；最后一段才是常驻答案。
        if (current.text) {
          current.processText = current.processText
            ? `${current.processText}\n\n${current.text}`
            : current.text;
        }
        current.text = text;
      }
      const reasoning = m.reasoning?.trim() ? m.reasoning : '';
      if (reasoning) {
        current.reasoning = current.reasoning
          ? `${current.reasoning}\n\n${reasoning}`
          : reasoning;
      }
      const images = contentImages(m.content);
      if (images.length) {
        current.images = current.images ? [...current.images, ...images] : images;
      }
      for (const call of m.toolCalls ?? []) {
        const view: ToolView = {
          callId: call.id,
          name: call.name,
          input: toolInputText(call.input),
          output: '',
          isError: false,
        };
        current.tools = current.tools ? [...current.tools, view] : [view];
        toolsByCall.set(call.id, view);
      }
      if (m.durationMs && m.durationMs > 0) {
        current.durationMs = m.durationMs;
      }
      const replied = m.createdAt ? Date.parse(m.createdAt) : NaN;
      if (Number.isFinite(replied)) lastReplyAt = replied;
      continue;
    }

    if (m.role === 'tool') {
      const view = m.toolCallId ? toolsByCall.get(m.toolCallId) : undefined;
      if (!view) continue;
      // 只有属于当前回合的工具结果才推进末尾，避免迟到的旧结果把分支点拉长。
      if (current?.tools?.some((tool) => tool.callId === m.toolCallId)) {
        current.endIndex = i;
      }
      const out = messageText(m);
      view.output = out;
      view.artifacts = m.artifacts ?? undefined;
      // 工具结果是错误时后端会把错误也写成正文；没有结构化标记时
      // 用「是否以 Error 开头」做保守判断，避免把失败画成成功。
      view.isError = /^error[:：]/i.test(out.trim());
      continue;
    }

    // system prompt 只给模型看，出现即结束当前回合（正常不会出现在中间）。
    flush();
  }
  flush();
  return rows;
}

/** formatWorkDuration 与桌面 types.FormatDuration 同口径。 */
export function formatWorkDuration(ms?: number): string {
  if (!ms || ms <= 0) return '';
  if (ms < 1000) return '不到 1 秒';
  const total = Math.floor(ms / 1000);
  if (total < 60) return `${total} 秒`;
  return `${Math.floor(total / 60)} 分 ${total % 60} 秒`;
}
