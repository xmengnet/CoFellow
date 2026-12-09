// Composer 草稿的共用规则与存储语义（Web + 手机端共用；桌面端是 Go，独立实现）。
//
// # 为什么抽到 shared
//
// 「切走再回来，输到一半的内容还在不在」是用户最容易当成 bug 的体验：
// 两端各写一份 `sessionStorage` / `AsyncStorage` 逻辑，很快就出现
// 「网页刷新还在、手机返回就丢」「新任务页一端存一端不存」这类不一致。
// 这里只放**与平台无关**的部分：
//   - 草稿槽键：真实会话用 sessionId，新任务态用固定键（与桌面
//     draftKeyNewTask 同名，便于对口径）；
//   - 空内容即删除：纯空白草稿不落盘，避免残留一堆空串（对齐桌面
//     stashInputLocked 的 TrimSpace 语义）；
//   - 去抖写入 + 切会话前 flush：逐字符写存储既慢又会把存储写爆。
//
// 平台只负责提供 `DraftStorage`（Web = sessionStorage，手机 = AsyncStorage）
// 与分区前缀（手机端按配对 capability 哈希分区，避免换设备后串草稿）。

/** 新任务（尚未创建会话）的草稿槽键；与桌面 draftKeyNewTask 取值一致。 */
export const DRAFT_NEW_TASK_KEY = '__new_task__';

/** 存储 key 前缀：带版本号，将来换结构时可以整体作废旧数据。 */
export const DRAFT_STORAGE_PREFIX = 'cofellow.draft.v1';

/**
 * 单条草稿的最大字符数。
 *
 * 超长粘贴（日志、整份文件）会把移动端存储写得很慢，而输入框本身也不适合
 * 承载这种体积；截断比整份丢弃更容易解释，也不会让用户以为「内容被清空了」。
 */
export const DRAFT_MAX_CHARS = 100_000;

/** draftSlot 把会话 id 折成草稿槽：空 id 一律落到新任务槽。 */
export function draftSlot(sessionId: string | null | undefined): string {
  const id = typeof sessionId === 'string' ? sessionId.trim() : '';
  return id || DRAFT_NEW_TASK_KEY;
}

/** draftStorageKey 拼出最终存储键：前缀 + 分区 + 槽，分区为空时省略。 */
export function draftStorageKey(scope: string, slot: string): string {
  const prefix = scope ? `${DRAFT_STORAGE_PREFIX}:${scope}` : DRAFT_STORAGE_PREFIX;
  return `${prefix}:${slot}`;
}

/**
 * DraftStorage 是平台存储的最小接口。
 *
 * 允许同步或异步实现：Web 的 sessionStorage 同步，手机端 AsyncStorage 异步，
 * store 内部一律按 Promise 处理。
 */
export interface DraftStorage {
  getItem(key: string): string | null | Promise<string | null>;
  setItem(key: string, value: string): void | Promise<void>;
  removeItem(key: string): void | Promise<void>;
  /** 可选：枚举全部 key（用于换设备/解除配对时整片清理）。 */
  keys?(): readonly string[] | Promise<readonly string[]>;
}

export interface ComposerDraftStoreOptions {
  storage: DraftStorage;
  /**
   * 分区前缀（通常由平台提供）。
   *
   * 手机端用配对目标的 scope：换桌面/重配对后旧草稿不再出现；
   * Web 端固定一个值即可（同一浏览器即同一份草稿）。
   */
  scope?: string;
  /** 去抖毫秒数；<= 0 表示立即写。 */
  debounceMs?: number;
}

/** normalizeDraft 收敛值：纯空白视为「没有草稿」（返回 null）。 */
function normalizeDraft(text: string): string | null {
  if (typeof text !== 'string') return null;
  if (text.trim() === '') return null;
  return text.length > DRAFT_MAX_CHARS ? text.slice(0, DRAFT_MAX_CHARS) : text;
}

/**
 * ComposerDraftStore 管理按槽分区的草稿。
 *
 * 写路径全部经过 `save`：同一个槽的连续输入合并成一次落盘（去抖），
 * 切会话前调用 `flush` 把挂起的写落完，再 `load` 新槽。
 */
export class ComposerDraftStore {
  private readonly storage: DraftStorage;
  private readonly scope: string;
  private readonly debounceMs: number;
  /** 待落盘的槽 → 文本（null 表示删除）。按槽存，跨槽切换不会互相覆盖。 */
  private readonly pending = new Map<string, string | null>();
  private timer: ReturnType<typeof setTimeout> | null = null;

  constructor(options: ComposerDraftStoreOptions) {
    this.storage = options.storage;
    this.scope = options.scope ?? '';
    this.debounceMs = options.debounceMs ?? 300;
  }

  /** keyOf 暴露存储键，便于调试与测试。 */
  keyOf(slot: string): string {
    return draftStorageKey(this.scope, slot);
  }

  /** load 读取某个槽的草稿；有未落盘的写时以内存里的最新值为准。 */
  async load(slot: string): Promise<string> {
    if (this.pending.has(slot)) {
      return this.pending.get(slot) ?? '';
    }
    try {
      const raw = await this.storage.getItem(this.keyOf(slot));
      return typeof raw === 'string' ? raw : '';
    } catch {
      return '';
    }
  }

  /**
   * save 记录一次输入。
   *
   * 会话 id 为空时调用方应传 draftSlot(undefined)，这里不做二次判定：
   * 槽的语义只有 draftSlot 一处负责。
   */
  save(slot: string, text: string): void {
    this.pending.set(slot, normalizeDraft(text));
    this.schedule();
  }

  /** clear 删除某个槽的草稿（发送成功、/new 等）。 */
  clear(slot: string): void {
    this.save(slot, '');
  }

  /** hasPending 判断是否有未落盘的写（测试与调试用）。 */
  hasPending(): boolean {
    return this.pending.size > 0;
  }

  /** flush 立刻落盘所有挂起的写；失败静默（草稿是尽力而为的能力）。 */
  async flush(): Promise<void> {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    if (this.pending.size === 0) return;
    const entries = [...this.pending.entries()];
    this.pending.clear();
    for (const [slot, value] of entries) {
      try {
        if (value === null) {
          await this.storage.removeItem(this.keyOf(slot));
        } else {
          await this.storage.setItem(this.keyOf(slot), value);
        }
      } catch {
        /* 写失败只影响下次恢复，不打断当前输入 */
      }
    }
  }

  /**
   * clearAll 删除本分区下的全部草稿。
   *
   * 只在平台提供 keys() 时生效（手机端换设备/解除配对时调用）。
   */
  async clearAll(): Promise<void> {
    if (!this.storage.keys) return;
    const prefix = `${this.keyOf('')}`;
    this.pending.clear();
    try {
      const keys = await this.storage.keys();
      const mine = keys.filter((key) => key.startsWith(prefix));
      for (const key of mine) await this.storage.removeItem(key);
    } catch {
      /* ignore */
    }
  }

  private schedule(): void {
    if (this.debounceMs <= 0) {
      void this.flush();
      return;
    }
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.timer = null;
      void this.flush();
    }, this.debounceMs);
  }
}
