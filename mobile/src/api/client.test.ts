// 「桌面不可达」的归类规则：列表绿点、常驻通知、全局重连气泡都建立在这上面。
//
// 关键区别：网关在桌面隧道断开时用标准库 http.NotFound 回纯文本 404，
// 而桌面自己的接口 404 是 JSON（writeError）。前者是断线，后者是业务错误，
// 不能混成一条「404 page not found」丢给用户。

import { afterEach, describe, expect, it, vi } from 'vitest';

import {
  APIError,
  Client,
  currentUserAgent,
  isOfflineError,
  mobileUserAgentFor,
  PHONE_CLIENT_HEADER,
  setMobileUserAgent,
} from './client';
import type { AttachmentMeta } from './types';
import type { Target } from './link';

const target: Target = {
  gateway: true,
  base: 'https://gateway.example',
  capability: 'a'.repeat(24),
};

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

async function failure(p: Promise<unknown>): Promise<APIError> {
  try {
    await p;
  } catch (e) {
    if (e instanceof APIError) return e;
    throw e;
  }
  throw new Error('expected the request to fail');
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('Client 可达性归类', () => {
  it('网关离线的纯文本 404 → offline，且不把原文抛给界面', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('404 page not found\n', { status: 404 })),
    );
    const onReachable = vi.fn();
    const onUnreachable = vi.fn();
    const client = new Client(target, 1000, { onReachable, onUnreachable });

    const err = await failure(client.health());

    expect(isOfflineError(err)).toBe(true);
    expect(err.message).not.toContain('404 page not found');
    expect(onUnreachable).toHaveBeenCalledTimes(1);
    expect(onReachable).not.toHaveBeenCalled();
  });

  it('桌面自己的 JSON 404（会话不存在）不算断线', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(404, { error: 'session not found' })),
    );
    const onReachable = vi.fn();
    const onUnreachable = vi.fn();
    const client = new Client(target, 1000, { onReachable, onUnreachable });

    const err = await failure(client.getSession('missing'));

    expect(isOfflineError(err)).toBe(false);
    expect(err.message).toBe('session not found');
    expect(onReachable).toHaveBeenCalledTimes(1);
    expect(onUnreachable).not.toHaveBeenCalled();
  });

  it('网络层失败（fetch 抛错）按 offline 处理', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('Network request failed');
      }),
    );
    const onUnreachable = vi.fn();
    const client = new Client(target, 1000, { onUnreachable });

    const err = await failure(client.health());

    expect(err.status).toBe(0);
    expect(isOfflineError(err)).toBe(true);
    expect(onUnreachable).toHaveBeenCalledTimes(1);
  });

  it('成功响应把在线态拉回 true', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true })),
    );
    const onReachable = vi.fn();
    const client = new Client(target, 1000, { onReachable });

    await client.health();

    expect(onReachable).toHaveBeenCalledTimes(1);
  });
  it('每个 REST 请求都带手机标识头（桌面据此显示手机在线）', async () => {
    let seen: Record<string, string> | undefined;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_url: string, init?: RequestInit) => {
        seen = init?.headers as Record<string, string>;
        return jsonResponse(200, {});
      }),
    );
    const client = new Client(target, 1000);

    await client.health();

    expect(seen?.[PHONE_CLIENT_HEADER]).toBe('rn');
  });
  it('REST 请求带我们自己的 UA，而不是 RN 默认的', async () => {
    let seen: Record<string, string> | undefined;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_url: string, init?: RequestInit) => {
        seen = init?.headers as Record<string, string>;
        return jsonResponse(200, {});
      }),
    );
    const client = new Client(target, 1000);

    await client.health();

    expect(seen?.['User-Agent']).toMatch(/^CoFellow-Mobile/);
    // RN 的 OkHttp / CFNetwork 默认 UA 不能漏出去
    expect(seen?.['User-Agent']).not.toMatch(/okhttp|cfnetwork/i);
  });
  it('注入平台与版本后 UA 形如 CoFellow-Mobile/0.1.0 (android)', async () => {
    setMobileUserAgent(mobileUserAgentFor('android', '0.1.0'));
    let seen: Record<string, string> | undefined;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_url: string, init?: RequestInit) => {
        seen = init?.headers as Record<string, string>;
        return jsonResponse(200, {});
      }),
    );
    const client = new Client(target, 1000);

    await client.health();

    expect(seen?.['User-Agent']).toBe('CoFellow-Mobile/0.1.0 (android)');
    setMobileUserAgent(''); // 复原，避免影响其它用例
    expect(currentUserAgent()).toBe('CoFellow-Mobile');
  });
});

describe('Client 附件', () => {
  const att: AttachmentMeta = {
    id: 'att_1_a',
    name: '设计稿.png',
    size: 123,
    mimeType: 'image/png',
    path: '/home/dev/.config/CoFellow/attachments/att_1_a_设计稿.png',
    url: '/api/attachments/att_1_a',
  };

  it('uploadAttachments 用 XHR 发 multipart（fetch 不支持 RN 文件段）', async () => {
    class FakeXHR {
      static last: FakeXHR | null = null;
      method = '';
      url = '';
      body: unknown;
      status = 0;
      responseText = '';
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      ontimeout: (() => void) | null = null;

      open(method: string, url: string) {
        this.method = method;
        this.url = url;
        FakeXHR.last = this;
      }
      setRequestHeader() {
        /* Accept 头由实现设置，这里不校验 */
      }
      send(body: unknown) {
        this.body = body;
      }
      respond(status: number, text: string) {
        this.status = status;
        this.responseText = text;
        this.onload?.();
      }
    }
    vi.stubGlobal('XMLHttpRequest', FakeXHR);
    const client = new Client(target, 1000);

    const pending = client.uploadAttachments([
      { uri: 'file:///cache/a.png', name: 'a.png', mimeType: 'image/png' },
    ]);

    const xhr = FakeXHR.last;
    expect(xhr).not.toBeNull();
    expect(xhr?.method).toBe('POST');
    expect(xhr?.url).toBe(`https://gateway.example/c/${target.capability}/api/attachments`);
    expect(xhr?.body).toBeInstanceOf(FormData);

    xhr?.respond(201, JSON.stringify({ attachments: [att], count: 1 }));
    await expect(pending).resolves.toEqual([att]);
  });

  it('附件上传也带手机标识头', async () => {
    class RecordingXHR {
      static last: RecordingXHR | null = null;
      headers: Record<string, string> = {};
      status = 201;
      responseText = JSON.stringify({ attachments: [], count: 0 });
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      ontimeout: (() => void) | null = null;

      open() {
        RecordingXHR.last = this;
      }
      setRequestHeader(key: string, value: string) {
        this.headers[key] = value;
      }
      send() {
        this.onload?.();
      }
    }
    vi.stubGlobal('XMLHttpRequest', RecordingXHR);
    const client = new Client(target, 1000);

    await client.uploadAttachments([
      { uri: 'file:///cache/a.png', name: 'a.png', mimeType: 'image/png' },
    ]);

    expect(RecordingXHR.last?.headers[PHONE_CLIENT_HEADER]).toBe('rn');
  });

  it('uploadAttachments 的网关纯文本 404 也归为断线', async () => {
    class FakeXHR {
      static last: FakeXHR | null = null;
      status = 0;
      responseText = '';
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      ontimeout: (() => void) | null = null;
      open() {
        FakeXHR.last = this;
      }
      setRequestHeader() {}
      send() {}
      respond(status: number, text: string) {
        this.status = status;
        this.responseText = text;
        this.onload?.();
      }
    }
    vi.stubGlobal('XMLHttpRequest', FakeXHR);
    const client = new Client(target, 1000);

    const pending = client.uploadAttachments([
      { uri: 'file:///cache/a.png', name: 'a.png', mimeType: 'image/png' },
    ]);
    FakeXHR.last?.respond(404, '404 page not found\n');

    const err = await pending.catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    expect(isOfflineError(err)).toBe(true);
  });

  it('submit 把附件元数据整份回传', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { SubmissionID: 'sub', TurnID: 'turn', Queued: true }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    await client.submit('sess-1', '', 'idem-1', [att]);

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const body = JSON.parse(String(init.body)) as { text: string; attachments: AttachmentMeta[] };
    expect(body.text).toBe('');
    expect(body.attachments).toEqual([att]);
  });

  it('没有附件时不发送 attachments 字段（保持旧桌面兼容）', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { SubmissionID: 'sub', TurnID: 'turn', Queued: true }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    await client.submit('sess-1', '你好', 'idem-1');

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).not.toHaveProperty('attachments');
  });
});

describe('Client 项目', () => {
  it('createProject 提交名称与桌面路径', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(201, { id: 'proj_1', name: 'CoFellow', path: '/srv/cofellow' }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    const project = await client.createProject({
      name: ' CoFellow ',
      path: ' /srv/cofellow ',
    });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe(`https://gateway.example/c/${target.capability}/api/projects`);
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({
      name: 'CoFellow',
      path: '/srv/cofellow',
    });
    expect(project.id).toBe('proj_1');
  });

  it('路径留空时不发 path，让桌面使用当前工作区', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(201, { id: 'proj_2', name: 'Demo' }));
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    await client.createProject({ name: 'Demo', path: '   ' });

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({ name: 'Demo' });
  });
});

describe('Client 目录浏览', () => {
  it('listDirectories 带上 path 与 hidden，并解析子目录', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        path: '/home/u',
        parent: '/home',
        home: '/home/u',
        entries: [
          { name: 'VSCode', path: '/home/u/VSCode' },
          { name: 'Downloads', path: '/home/u/Downloads' },
        ],
      }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    const res = await client.listDirectories({ path: ' /home/u ', hidden: true });

    const [url] = fetchMock.mock.calls[0] as unknown as [string];
    expect(url).toBe(
      `https://gateway.example/c/${target.capability}/api/fs/dirs?path=%2Fhome%2Fu&hidden=1`,
    );
    expect(res.path).toBe('/home/u');
    expect(res.entries?.map((e) => e.name)).toEqual(['VSCode', 'Downloads']);
  });

  it('path 留空时不发 path，让桌面从家目录起步', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { path: '/home/u', parent: '/home', home: '/home/u', entries: [] }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    await client.listDirectories();

    const [url] = fetchMock.mock.calls[0] as unknown as [string];
    expect(url).toBe(`https://gateway.example/c/${target.capability}/api/fs/dirs`);
  });
});

describe('Client 分支', () => {
  it('forkSession 提交 throughMessage，返回新会话实体', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(201, { id: 'sess_branch', title: '分支 · 原会话' }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    const branch = await client.forkSession('sess_1', 7);

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe(`https://gateway.example/c/${target.capability}/api/sessions/sess_1/fork`);
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({ throughMessage: 7 });
    expect(branch.id).toBe('sess_branch');
  });

  it('forkSession 带 worktree 选项时提交 worktree:true', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(201, { id: 'sess_branch', title: '分支 · 原会话' }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    await client.forkSession('sess_1', 7, { worktree: true });

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({ throughMessage: 7, worktree: true });
  });
});

describe('Client 输入区默认值', () => {
  it('getComposerDefaults 同时读取权限默认值与运行中发送方式', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        config: {
          permission: { mode: 'guarded', planEnabled: false },
          behavior: { sendMode: 'steer' },
        },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    const defaults = await client.getComposerDefaults();

    const [url] = fetchMock.mock.calls[0] as unknown as [string];
    expect(url).toBe(`https://gateway.example/c/${target.capability}/api/config`);
    expect(defaults).toEqual({ mode: 'guarded', planEnabled: false, sendMode: 'steer' });
  });

  it('发送方式缺失或未知时按排队处理（与 desktop config.Normalize 同口径）', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { config: {} }));
    vi.stubGlobal('fetch', fetchMock);
    const client = new Client(target, 1000);

    const defaults = await client.getComposerDefaults();

    expect(defaults.sendMode).toBe('queue');
    // planEnabled 缺省视为开启，与 internal/config.DefaultPlanEnabled 一致。
    expect(defaults.planEnabled).toBe(true);
    expect(defaults.mode).toBe('');
  });
});

describe('Client.listSubagents', () => {
  it('解析子智能体列表：childSessionId 与运行态都要拿到', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        items: [
          {
            agentId: 'agent_1',
            childSessionId: 'sess_sub_1',
            subagentType: 'explore',
            title: '调研子智能体查看方式',
            status: 'running',
            summary: '正在读取文件',
            startedAt: '2026-12-01T10:00:00Z',
            running: true,
          },
        ],
      }),
    );
    vi.stubGlobal('fetch', fetchMock);

    const client = new Client(target);
    const items = await client.listSubagents('sess_parent');

    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      agentId: 'agent_1',
      childSessionId: 'sess_sub_1',
      subagentType: 'explore',
      status: 'running',
      running: true,
    });
    const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
    expect(url).toContain('/api/sessions/sess_parent/subagents');
  });

  it('items 为 null 时返回空数组（服务端空列表的两种形态都要能消化）', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse(200, { items: null })));
    const client = new Client(target);
    await expect(client.listSubagents('sess_parent')).resolves.toEqual([]);
  });
});

describe('createSession worktree', () => {
  it('把 worktree 参数透传给会话创建接口', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(201, { id: 's1', title: '任务', messages: [] }),
    );
    vi.stubGlobal('fetch', fetchMock);

    const client = new Client(target, 1000);
    await client.createSession('任务', undefined, 'proj_1', {
      worktree: true,
      worktreeRef: 'main',
    });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe(`https://gateway.example/c/${target.capability}/api/sessions`);
    expect(JSON.parse(String(init.body))).toEqual({
      title: '任务',
      projectId: 'proj_1',
      worktree: true,
      worktreeRef: 'main',
    });
  });
});
