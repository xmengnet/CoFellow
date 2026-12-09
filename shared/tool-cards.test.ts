import { describe, expect, it } from 'vitest';

import type { ToolView } from './history';
import { buildToolCard, formatToolDuration } from './tool-cards';

/** tool 构造一条工具视图；默认是执行中的 bash。 */
function tool(overrides: Partial<ToolView> = {}): ToolView {
  return {
    callId: 'call_1',
    name: 'bash',
    input: JSON.stringify({ command: 'ls -la' }),
    output: '',
    isError: false,
    status: 'running',
    ...overrides,
  };
}

describe('buildToolCard 分派', () => {
  it('bash → 命令卡，命令取第一行', () => {
    const card = buildToolCard(
      tool({ input: JSON.stringify({ command: 'echo 1\necho 2' }) }),
    );
    expect(card.kind).toBe('bash');
    if (card.kind !== 'bash') return;
    expect(card.command).toBe('echo 1');
    expect(card.statusText).toBe('执行中');
  });

  it('web_search → 搜索卡，解析出结果与来源', () => {
    const output = [
      'Web search results for query: "golang" (via tavily)',
      '',
      '- [Go](https://go.dev) - 官网',
    ].join('\n');
    const card = buildToolCard(
      tool({
        name: 'web_search',
        input: JSON.stringify({ query: 'golang' }),
        output,
        status: 'done',
      }),
    );
    expect(card.kind).toBe('search');
    if (card.kind !== 'search') return;
    expect(card.query).toBe('golang');
    expect(card.source).toBe('tavily');
    expect(card.count).toBe(1);
    expect(card.results[0].host).toBe('go.dev');
  });

  it('搜索卡优先用工具输入里的 query（解析失败时它是唯一来源）', () => {
    const card = buildToolCard(
      tool({ name: 'web_search', input: JSON.stringify({ query: 'rust' }), output: '乱码' }),
    );
    expect(card.kind).toBe('search');
    if (card.kind !== 'search') return;
    expect(card.query).toBe('rust');
    expect(card.count).toBe(0);
  });

  it('web_fetch → 抓取卡，取页面地址与标题', () => {
    const card = buildToolCard(
      tool({
        name: 'web_fetch',
        input: JSON.stringify({ url: 'https://example.com/a' }),
        output: 'Fetched page: 示例页\n\nURL: https://example.com/a',
        status: 'done',
      }),
    );
    expect(card.kind).toBe('fetch');
    if (card.kind !== 'fetch') return;
    expect(card.url).toBe('https://example.com/a');
    expect(card.host).toBe('example.com');
    expect(card.pageTitle).toBe('示例页');
  });

  it('write/edit → 文件卡，拆出文件名与目录', () => {
    const card = buildToolCard(
      tool({
        name: 'edit',
        input: JSON.stringify({ file_path: '/home/me/proj/a/b.go' }),
        status: 'done',
      }),
    );
    expect(card.kind).toBe('file');
    if (card.kind !== 'file') return;
    expect(card.action).toBe('编辑');
    expect(card.fileName).toBe('b.go');
    expect(card.dir).toBe('/home/me/proj/a');
  });

  it('read → 文件卡，动作是「查阅」', () => {
    const card = buildToolCard(
      tool({ name: 'read', input: JSON.stringify({ file_path: '/a/b.md' }), status: 'done' }),
    );
    expect(card.kind).toBe('file');
    if (card.kind !== 'file') return;
    expect(card.action).toBe('查阅');
  });

  it('未归类工具 → 通用卡，标题用 shared 的 toolTitle', () => {
    const card = buildToolCard(
      tool({
        name: 'todo_write',
        input: JSON.stringify({ description: '更新任务列表' }),
        status: 'done',
      }),
    );
    expect(card.kind).toBe('generic');
    if (card.kind !== 'generic') return;
    expect(card.title).toBe('更新任务列表');
    expect(card.action).toBe('已执行');
  });

  it('失败时动作词是「执行失败」', () => {
    const card = buildToolCard(
      tool({
        name: 'todo_write',
        input: JSON.stringify({ description: '更新任务' }),
        isError: true,
        status: 'error',
        output: 'Error: boom',
      }),
    );
    expect(card.kind).toBe('generic');
    if (card.kind !== 'generic') return;
    expect(card.action).toBe('执行失败');
    expect(card.status).toBe('error');
  });

  it('探索类工具的动作词是「已探索」', () => {
    const card = buildToolCard(
      tool({ name: 'grep', input: JSON.stringify({ query: 'foo' }), status: 'done' }),
    );
    expect(card.category).toBe('explore');
    expect(card.kind).toBe('generic');
    if (card.kind !== 'generic') return;
    expect(card.action).toBe('已探索');
  });

  it('key 用 callId（流式增量改写内容时组件不重挂）', () => {
    const card = buildToolCard(tool({ callId: 'call_abc' }));
    expect(card.key).toBe('call_abc');
  });

  it('非 JSON 输入（裸命令串）不丢内容', () => {
    const card = buildToolCard(tool({ input: 'ls -la' }));
    expect(card.kind).toBe('bash');
    if (card.kind !== 'bash') return;
    expect(card.command).toBe('ls -la');
  });
});

describe('formatToolDuration', () => {
  it('小于 1 秒用毫秒', () => {
    expect(formatToolDuration(0)).toBe('1ms');
    expect(formatToolDuration(340)).toBe('340ms');
  });

  it('大于等于 1 秒用秒（一位小数）', () => {
    expect(formatToolDuration(1000)).toBe('1.0s');
    expect(formatToolDuration(2345)).toBe('2.3s');
  });

  it('缺失时不显示', () => {
    expect(formatToolDuration(undefined)).toBe('');
    expect(formatToolDuration(-1)).toBe('');
  });
});
