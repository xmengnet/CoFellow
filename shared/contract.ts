// 渲染逻辑共用的数据契约。
//
// 为什么单独一份而不是直接 import 两端的 types：
//   - shared/ 不能 import web/ 或 mobile/（那会让目录依赖成环，也让 Metro 与
//     Vite 的 watch 互相牵扯）；
//   - 这里只声明「会话渲染真正读到的字段」，是两端契约的交集子集。
//
// 由于 TypeScript 是结构化类型，mobile 与 web 各自的完整类型都能直接赋给这些
// 契约类型，调用方无需转换。防漂移靠两端各一行编译期断言（见各端 types 尾部）。
//
// 内容与 mobile/src/api/types.ts 对应片段逐字一致：那 5 个函数是消息折文本的
// 唯一口径，两端必须同源，否则同一条消息在手机与网页上会长得不一样。

export type ContentBlock = {
  type: string;
  text?: string;
  name?: string;
  uri?: string;
  dataUrl?: string;
  mediaType?: string;
};

export type MessageContent = string | ContentBlock[] | null;

export type Role = 'user' | 'assistant' | 'tool' | 'system';

export interface ToolCall {
  id: string;
  name: string;
  input?: unknown;
}

/** ToolArtifact 是工具产出的截图/文件；图片通过 /api/artifacts 读取。 */
export interface ToolArtifact {
  id: string;
  kind: 'image' | 'file' | string;
  path?: string;
  name?: string;
  mime?: string;
  bytes?: number;
  width?: number;
  height?: number;
  label?: string;
}

/**
 * Citation 一条正文引用。
 *
 * start/end 是 **Unicode 码点**下标（Go 侧 rune 下标），不是 JS 的 UTF-16
 * 单元下标。中文正文里两者不同，必须用 Array.from 转码点后再切。
 */
export interface Citation {
  url: string;
  title?: string;
  start: number;
  end: number;
}

/**
 * MessageOrigin 是「这条 user 消息不是我敲的」的结构化来源。
 * 与 Go 侧 types.MessageOrigin 同形（docs/kernel/cross-session-message-origin-spec.md §2.1）。
 */
export interface MessageOrigin {
  kind: string;
  sessionId?: string;
  sessionTitle?: string;
  buddyId?: string;
  buddyName?: string;
}

export interface Message {
  id?: string;
  role: Role;
  content: MessageContent;
  toolCalls?: ToolCall[];
  toolCallId?: string;
  reasoning?: string;
  /** 工具产出的截图/文件；只出现在 role=tool 的消息上。 */
  artifacts?: ToolArtifact[] | null;
  /** 助手消息的耗时（桌面端折算的「已工作 N 秒」）。 */
  durationMs?: number;
  createdAt?: string;
  displayText?: string;
  /** 宿主注入、不是用户真实输入的 user 消息（截图回灌、记忆索引公告等）。 */
  synthetic?: boolean;
  /** 跨会话来源（伙伴派活 / 委派回报）；缺席表示用户亲手输入。 */
  origin?: MessageOrigin;
  /** 正文引用角标（服务端联网工具返回的 annotations）；区间是码点下标。 */
  citations?: Citation[];
}

/**
 * MessageAttachment 是用户消息里可直接展示的附件。
 *
 * 图片来自 ContentBlock.dataUrl（服务端 ≤4MB 会内嵌）；文件只有本地路径，
 * 手机不提供按路径读取，因此只展示名称与类型。
 */
export interface MessageAttachment {
  kind: 'image' | 'file';
  name: string;
  mimeType?: string;
  dataUrl?: string;
  uri?: string;
}

export type PendingKind = 'permission' | 'question' | 'plan.approval';

export interface PendingInteraction {
  kind: PendingKind;
  requestId: string;
  sessionId?: string;
  payload?: unknown;
}

/** 最近一次请求的输入 token 分类（session.lastBreakdown）。 */
export interface ContextBreakdown {
  messages?: number;
  systemTools?: number;
  mcpTools?: number;
  skills?: number;
  systemPrompt?: number;
  /** 每轮注入的合成注记（项目指令/技能清单/提醒等），对应原版 meta_user_context。 */
  metaUserContext?: number;
  /** 旧版残差类（Total - 已知来源）；桌面已改为等比收敛，这里只为读旧会话数据。 */
  other?: number;
  total?: number;
}

export interface ContentImage {
  uri: string;
  mediaType?: string;
  name?: string;
}

/** contentToText 把两种形态的 content 折成纯文本（M2 之前先用它渲染）。 */
export function contentToText(content: MessageContent): string {
  if (content == null) return '';
  if (typeof content === 'string') return content;
  const parts: string[] = [];
  for (const block of content) {
    if (block.type === 'text' && block.text) parts.push(block.text);
  }
  return parts.join('\n\n');
}

/** contentImages 提取 content 里的图片块；dataUrl 优先于 uri。 */
export function contentImages(content: MessageContent): ContentImage[] {
  if (!Array.isArray(content)) return [];
  const out: ContentImage[] = [];
  for (const block of content) {
    if (block.type !== 'image') continue;
    const uri = block.dataUrl || block.uri || '';
    if (!uri) continue;
    out.push({ uri, mediaType: block.mediaType, name: block.name });
  }
  return out;
}

/** messageText 优先用 displayText，其次折叠 content（与桌面口径一致）。 */
export function messageText(msg: Message): string {
  if (msg.displayText) return msg.displayText;
  return contentToText(msg.content);
}

/** toolInputText 把工具参数序列化成可显示的字符串。 */
export function toolInputText(input: unknown): string {
  if (input == null) return '';
  if (typeof input === 'string') return input;
  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

/** messageAttachments 从内容块里提取图片与文件附件。 */
export function messageAttachments(msg: Message): MessageAttachment[] {
  if (!Array.isArray(msg.content)) return [];
  const out: MessageAttachment[] = [];
  for (const block of msg.content) {
    if (block.type === 'image') {
      out.push({
        kind: 'image',
        name: block.name || '图片',
        mimeType: block.mediaType,
        dataUrl: block.dataUrl,
        uri: block.uri,
      });
    } else if (block.type === 'file') {
      out.push({
        kind: 'file',
        name: block.name || '附件',
        mimeType: block.mediaType,
        uri: block.uri,
      });
    }
  }
  return out;
}
