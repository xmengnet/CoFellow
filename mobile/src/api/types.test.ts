// 契约解码的回归测试：这几条都是「照直觉写就会错」的地方。
//
//   - /api/sessions 是信封，不是裸数组（Go 版曾因此连不上）；
//   - message.content 有两种形态；
//   - 快照里的 pendingInteractions 可能是 null。

import { describe, expect, it } from 'vitest';

import { contentToText, messageText, toolInputText, type SessionsResponse, type Snapshot } from './types';

describe('SessionsResponse', () => {
  it('解信封', () => {
    const raw = `{"count":2,"sessions":[
      {"id":"s1","title":"第一个","messageCount":3,"updatedAt":"2026-11-29T10:00:00Z","pinned":true},
      {"id":"s2","title":"第二个","messageCount":0,"updatedAt":"2026-11-29T09:00:00Z"}
    ]}`;
    const decoded = JSON.parse(raw) as SessionsResponse;
    expect(decoded.count).toBe(2);
    expect(decoded.sessions).toHaveLength(2);
    expect(decoded.sessions?.[0].pinned).toBe(true);
  });

  it('空列表是 null 而不是空数组（后端语义）', () => {
    const decoded = JSON.parse('{"count":0,"sessions":null}') as SessionsResponse;
    expect(decoded.sessions ?? []).toEqual([]);
  });
});

describe('message content', () => {
  it('纯字符串', () => {
    const msg = JSON.parse('{"role":"user","content":"hello"}');
    expect(contentToText(msg.content)).toBe('hello');
    expect(messageText(msg)).toBe('hello');
  });

  it('内容块数组：只拼 text 块，不掺 reasoning', () => {
    const msg = JSON.parse(`{"role":"assistant","content":[
      {"type":"text","text":"first"},
      {"type":"reasoning","text":"thinking"},
      {"type":"text","text":"second"}]}`);
    expect(contentToText(msg.content)).toBe('first\n\nsecond');
  });

  it('displayText 优先', () => {
    const msg = JSON.parse('{"role":"user","content":"raw","displayText":"[附件] a.png"}');
    expect(messageText(msg)).toBe('[附件] a.png');
  });

  it('null content 不炸', () => {
    const msg = JSON.parse('{"role":"assistant","content":null}');
    expect(contentToText(msg.content)).toBe('');
  });
});

describe('tool input', () => {
  it('对象序列化成缩进 JSON', () => {
    expect(toolInputText({ command: 'ls' })).toBe('{\n  "command": "ls"\n}');
  });
  it('字符串原样返回', () => {
    expect(toolInputText('{"command":"ls"}')).toBe('{"command":"ls"}');
  });
});

describe('Snapshot', () => {
  it('pendingInteractions 为 null 时可安全取用', () => {
    const snap = JSON.parse('{"session":null,"pendingInteractions":null}') as Snapshot;
    expect(snap.pendingInteractions ?? []).toEqual([]);
  });
  it('保留 lastTurnId / lastSeq（续订用）', () => {
    const snap = JSON.parse('{"session":null,"pendingInteractions":[],"lastTurnId":"t1","lastSeq":7}') as Snapshot;
    expect(snap.lastTurnId).toBe('t1');
    expect(snap.lastSeq).toBe(7);
  });
});
