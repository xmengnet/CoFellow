import { assetUrl } from '../../lib/basePath';
import type { MessageOrigin, ModelMessage, ToolArtifact, ToolStepItem } from '../../types';

export type ChatBlock =
  | { kind: 'reasoning'; id: string; text: string; streaming: boolean }
  | { kind: 'text'; id: string; text: string }
  | { kind: 'images'; id: string; images: string[] }
  | { kind: 'tool'; id: string; tool: ToolStepItem };

export interface UserTurn {
  id: string;
  role: 'user';
  createdAt?: string;
  messageIndex: number;
  text: string;
  images: string[];
  /** 跨会话来源；缺席表示用户亲手输入。 */
  origin?: MessageOrigin;
}

export interface AssistantTurn {
  id: string;
  role: 'assistant';
  createdAt?: string;
  durationMs?: number;
  blocks: ChatBlock[];
  isStreaming?: boolean;
}

export type ChatTurn = UserTurn | AssistantTurn;

interface ExtractedContent {
  text: string;
  images: string[];
  reasoning: string;
}

/**
 * 把消息 content 统一拆成文本、图片和 reasoning。
 *
 * 历史快照里 assistant 多数是纯字符串；用户消息可能是 ContentBlock[]（图片）。
 * 这里不猜顺序，只做“同一消息内部的稳定拆分”，跨消息顺序由 buildTurns 决定。
 */
export function extractContent(content: unknown): ExtractedContent {
  if (content == null) return { text: '', images: [], reasoning: '' };

  if (typeof content === 'string') {
    return { text: content, images: [], reasoning: '' };
  }

  if (Array.isArray(content)) {
    const texts: string[] = [];
    const images: string[] = [];
    const reasonings: string[] = [];

    for (const raw of content) {
      if (!raw || typeof raw !== 'object') continue;
      const block = raw as Record<string, unknown>;
      const type = String(block.type || '');
      if (type === 'text') {
        if (typeof block.text === 'string') texts.push(block.text);
      } else if (type === 'reasoning') {
        if (typeof block.text === 'string') reasonings.push(block.text);
      } else if (type === 'image') {
        const src = block.dataUrl || block.uri;
        if (typeof src === 'string' && src) images.push(src);
      } else if (type === 'file' || type === 'resource_link') {
        const name = typeof block.name === 'string' ? block.name : '';
        const uri = typeof block.uri === 'string' ? block.uri : '';
        if (name || uri) texts.push([name, uri].filter(Boolean).join(' '));
      }
    }

    return { text: texts.join('\n'), images, reasoning: reasonings.join('\n') };
  }

  if (typeof content === 'object') {
    const value = content as Record<string, unknown>;
    const text = typeof value.text === 'string' ? value.text : '';
    const reasoning = typeof value.reasoning === 'string' ? value.reasoning : '';
    return { text, images: [], reasoning };
  }

  return { text: '', images: [], reasoning: '' };
}

function toolCallStatus(call: {
  output?: string;
  err?: string;
  status?: 'running' | 'success' | 'error';
}): ToolStepItem['status'] {
  if (call.status) return call.status;
  if (call.err) return 'error';
  if (call.output !== undefined) return 'success';
  return 'running';
}

/**
 * 把流水消息收敛成“用户回合 / 助手回合 + 有序块”。
 *
 * 已知限制：服务端快照还没有有序 ContentBlock，因此同一 assistant 消息内只能
 * 按 reasoning → text → images → toolCalls 的稳定顺序重建；不能还原
 * “文本 → 工具 → 文本”的任意交错。Go 侧落有序块后，这里改为直接消费 blocks。
 */
/**
 * 模型直出图片的浏览器地址。
 *
 * assistant 消息的 Artifacts 里只有主机绝对路径，浏览器取不到；
 * 必须走 /api/artifacts/{session}/{generated}/{artifactID}（见 Go 侧
 * handlers_artifacts.go）。会话 ID 缺失时宁可不展示，也不拼一个必然 404 的地址。
 */
function generatedImageSources(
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

export function buildTurns(
  messages: ModelMessage[],
  streamingMessage: ModelMessage | null,
  sessionId?: string
): ChatTurn[] {
  const turns: ChatTurn[] = [];
  let currentAssistant: AssistantTurn | null = null;

  const ensureAssistant = (createdAt?: string): AssistantTurn => {
    if (!currentAssistant) {
      currentAssistant = {
        id: `assistant_${turns.length}`,
        role: 'assistant',
        createdAt,
        blocks: [],
      };
      turns.push(currentAssistant);
    }
    return currentAssistant;
  };

  messages.forEach((message, index) => {
    if (message.role === 'system') return;

    if (message.role === 'user') {
      // synthetic 是宿主注入的模型专用提示（截图回灌、记忆索引增量公告），
      // 不属于用户输入，不画气泡也不切断助手回合。
      if (message.synthetic) return;
      const parts = extractContent(message.content);
      // 中断标记是持久化给底层大模型的上下文提示，不应作为独立用户气泡渲染给用户
      if (parts.text.trim() === '[Request interrupted by user]') {
        return;
      }
      // 用户消息会切断助手回合，下一条 assistant 重新开一个回合。
      currentAssistant = null;
      turns.push({
        id: message.id || `user_${index}`,
        role: 'user',
        createdAt: message.createdAt,
        messageIndex: index,
        // /技能 与插件命令的 content 是展开后的长提示词；displayText 才是用户敲的原文。
        text: message.displayText?.trim() ? message.displayText : parts.text,
        images: parts.images,
        origin: message.origin,
      });
      return;
    }

    if (message.role === 'assistant') {
      const turn = ensureAssistant(message.createdAt);
      if (message.durationMs) {
        turn.durationMs = Math.max(turn.durationMs || 0, message.durationMs);
      }
      const parts = extractContent(message.content);
      const reasoning = [message.reasoning, parts.reasoning].filter(Boolean).join('\n');

      if (reasoning) {
        turn.blocks.push({
          kind: 'reasoning',
          id: `reasoning_${index}`,
          text: reasoning,
          streaming: false,
        });
      }
      if (parts.text) {
        turn.blocks.push({ kind: 'text', id: `text_${index}`, text: parts.text });
      }
      if (parts.images.length > 0) {
        turn.blocks.push({ kind: 'images', id: `images_${index}`, images: parts.images });
      }
      // 模型直出图片在 Artifacts 侧通道；属于回复内容，紧跟正文展示。
      const generated = generatedImageSources(sessionId, message.artifacts);
      if (generated.length > 0) {
        turn.blocks.push({ kind: 'images', id: `generated_${index}`, images: generated });
      }

      for (const [toolIndex, call] of (message.toolCalls || []).entries()) {
        const id = call.callId || call.id || `call_${index}_${toolIndex}`;
        turn.blocks.push({
          kind: 'tool',
          id,
          tool: {
            id,
            name: call.name,
            input: call.input,
            output: call.output,
            err: call.err,
            status: toolCallStatus(call),
            durationMs: call.durationMs,
          },
        });
      }
      return;
    }

    if (message.role === 'tool') {
      const turn = currentAssistant ?? ensureAssistant(message.createdAt);
      const output = extractContent(message.content).text;
      const id = message.toolCallId || `tool_${index}`;
      const existing = turn.blocks.find(
        (block): block is Extract<ChatBlock, { kind: 'tool' }> =>
          block.kind === 'tool' && block.id === id
      );

      if (existing) {
        existing.tool.output = output;
        if (existing.tool.status !== 'error') existing.tool.status = 'success';
      } else {
        turn.blocks.push({
          kind: 'tool',
          id,
          tool: {
            id,
            name: 'tool',
            input: null,
            output,
            status: 'success',
          },
        });
      }
    }
  });

  if (streamingMessage) {
    const parts = extractContent(streamingMessage.content);
    const turn: AssistantTurn = {
      id: 'streaming',
      role: 'assistant',
      createdAt: streamingMessage.createdAt,
      blocks: [],
      isStreaming: true,
    };

    const reasoning = [streamingMessage.reasoning, parts.reasoning].filter(Boolean).join('\n');
    if (reasoning) {
      turn.blocks.push({
        kind: 'reasoning',
        id: 'streaming_reasoning',
        text: reasoning,
        streaming: !parts.text && !(streamingMessage.toolCalls && streamingMessage.toolCalls.length),
      });
    }
    if (parts.text) {
      turn.blocks.push({ kind: 'text', id: 'streaming_text', text: parts.text });
    }
    if (parts.images.length > 0) {
      turn.blocks.push({ kind: 'images', id: 'streaming_images', images: parts.images });
    }
    for (const [toolIndex, call] of (streamingMessage.toolCalls || []).entries()) {
      const id = call.callId || call.id || `streaming_call_${toolIndex}`;
      turn.blocks.push({
        kind: 'tool',
        id,
        tool: {
          id,
          name: call.name,
          input: call.input,
          output: call.output,
          err: call.err,
          status: toolCallStatus(call),
          durationMs: call.durationMs,
        },
      });
    }

    turns.push(turn);
  }

  // 空回合（只有错误的占位）不渲染，避免消息流出现空白行。
  return turns.filter((turn) => turn.role === 'user' || turn.blocks.length > 0);
}

export function turnText(turn: AssistantTurn): string {
  return turn.blocks
    .filter((block): block is Extract<ChatBlock, { kind: 'text' }> => block.kind === 'text')
    .map((block) => block.text)
    .join('\n\n');
}

export function formatWorkDuration(durationMs?: number): string {
  if (!durationMs || durationMs <= 0) return '几秒';
  const totalSec = Math.round(durationMs / 1000);
  if (totalSec < 60) {
    return `${Math.max(1, totalSec)} 秒`;
  }
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  if (min < 60) {
    return sec > 0 ? `${min} 分 ${sec} 秒` : `${min} 分钟`;
  }
  const hour = Math.floor(min / 60);
  const remMin = min % 60;
  return sec > 0 ? `${hour} 小时 ${remMin} 分 ${sec} 秒` : `${hour} 小时 ${remMin} 分`;
}
