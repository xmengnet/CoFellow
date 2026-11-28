import { useEffect, useMemo, useState } from 'react';
import type { FormEvent } from 'react';
import { api } from '../../services/api';
import type { MCPServerView } from '../../types';
import { FormDialog } from '../../ui/primitives';
import { useAppStore } from '../../store/useAppStore';

interface McpServerDialogProps {
  open: boolean;
  server?: MCPServerView | null;
  onOpenChange: (open: boolean) => void;
  onSaved: () => Promise<void> | void;
}

function parseKV(raw: string, separator: '=' | ':'): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const index = trimmed.indexOf(separator);
    if (index <= 0) continue;
    const key = trimmed.slice(0, index).trim();
    const value = trimmed.slice(index + 1).trim();
    if (key) out[key] = value;
  }
  return out;
}

// MCP 服务器新建/编辑弹窗。
//
// 读取接口只返回 env/header 的键名（值属于凭据，不回传 Web）；
// 编辑时若不重新填写，保存会清空原值——这一点在表单里显式提示。
export function McpServerDialog({ open, server, onOpenChange, onSaved }: McpServerDialogProps) {
  const projects = useAppStore((s) => s.projects);
  const editing = Boolean(server);

  const [name, setName] = useState('');
  const [type, setType] = useState<'stdio' | 'http' | 'sse'>('stdio');
  const [command, setCommand] = useState('');
  const [args, setArgs] = useState('');
  const [url, setUrl] = useState('');
  const [env, setEnv] = useState('');
  const [headers, setHeaders] = useState('');
  const [timeoutMS, setTimeoutMS] = useState('30000');
  const [scope, setScope] = useState<'user' | 'workspace'>('user');
  const [projectID, setProjectID] = useState('');
  const [disabled, setDisabled] = useState(false);

  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<string | null>(null);

  const existingSecretHint = useMemo(() => {
    if (!editing || !server) return '';
    const parts: string[] = [];
    if (server.envKeys?.length) parts.push(`环境变量 ${server.envKeys.join(', ')}`);
    if (server.headerKeys?.length) parts.push(`请求头 ${server.headerKeys.join(', ')}`);
    return parts.length ? `已有 ${parts.join('；')}。值不会回传，留空保存将清除它们。` : '';
  }, [editing, server]);

  useEffect(() => {
    if (!open) return;
    const initialType = (server?.type as 'stdio' | 'http' | 'sse') || (server?.url ? 'http' : 'stdio');
    setName(server?.name || '');
    setType(initialType);
    setCommand(server?.command || '');
    setArgs(server?.args?.join(' ') || '');
    setUrl(server?.url || '');
    setEnv('');
    setHeaders('');
    setTimeoutMS(String(server?.timeoutMs || 30000));
    setScope(server?.scope === 'workspace' ? 'workspace' : 'user');
    setProjectID(server?.projectId || '');
    setDisabled(Boolean(server?.disabled));
    setBusy(false);
    setTesting(false);
    setError(null);
    setTestResult(null);
  }, [open, server]);

  const selectedProject = projects.find((p) => p.id === projectID);

  const buildServer = (): Record<string, unknown> => {
    const timeout = Number.parseInt(timeoutMS, 10);
    return {
      type,
      command: type === 'stdio' ? command.trim() : '',
      args: type === 'stdio' ? args.split(/\s+/).filter(Boolean) : [],
      url: type === 'stdio' ? '' : url.trim(),
      env: type === 'stdio' ? parseKV(env, '=') : {},
      headers: type === 'stdio' ? {} : parseKV(headers, ':'),
      timeoutMs: Number.isFinite(timeout) && timeout > 0 ? timeout : 30000,
      protocolVersion: server?.protocolVersion || 'auto',
      scope,
      projectId: scope === 'workspace' ? projectID : '',
      projectName: scope === 'workspace' ? selectedProject?.name || '' : '',
      projectPath: scope === 'workspace' ? selectedProject?.path || '' : '',
      disabled,
    };
  };

  const handleTest = async () => {
    setTesting(true);
    setError(null);
    setTestResult(null);
    try {
      const res = await api.testMcpServer(buildServer());
      if (res.ok) {
        setTestResult(
          res.tools && res.tools.length > 0
            ? `连接成功，发现工具：${res.tools.join(', ')}`
            : '连接成功（服务未暴露具体工具）'
        );
      } else {
        setError(res.error || '连接测试失败');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '连接测试失败');
    } finally {
      setTesting(false);
    }
  };

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName) {
      setError('请填写服务器名称');
      return;
    }
    if (type === 'stdio' && !command.trim()) {
      setError('本地 stdio 服务器需要启动命令');
      return;
    }
    if (type !== 'stdio' && !url.trim()) {
      setError('HTTP/SSE 服务器需要端点 URL');
      return;
    }
    if (scope === 'workspace' && !projectID) {
      setError('请选择绑定项目');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api.saveMcpServer(trimmedName, buildServer());
      await onSaved();
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存 MCP 服务器失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDialog
      error={error}
      open={open}
      submitLabel={editing ? '保存修改' : '添加服务器'}
      submitting={busy}
      title={editing ? `编辑 MCP 服务器 · ${server?.name}` : '添加 MCP 服务器'}
      description="保存后运行时会在约 1 秒内差分重连，不需要重启应用。"
      onOpenChange={onOpenChange}
      onSubmit={handleSubmit}
    >
      <label className="ui-field">
        <span className="ui-field__label">服务器名称</span>
        <input
          autoFocus={!editing}
          className="ui-input"
          disabled={editing}
          placeholder="例如 github、sqlite"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
      </label>

      <label className="ui-field">
        <span className="ui-field__label">传输类型</span>
        <select
          className="ui-input"
          value={type}
          onChange={(event) => setType(event.target.value as 'stdio' | 'http' | 'sse')}
        >
          <option value="stdio">本地 stdio</option>
          <option value="http">Streamable HTTP</option>
          <option value="sse">Legacy SSE</option>
        </select>
      </label>

      {type === 'stdio' ? (
        <>
          <label className="ui-field">
            <span className="ui-field__label">启动命令</span>
            <input
              className="ui-input"
              placeholder="npx / uvx / /usr/local/bin/my-mcp"
              value={command}
              onChange={(event) => setCommand(event.target.value)}
            />
          </label>
          <label className="ui-field">
            <span className="ui-field__label">运行参数（空格分隔）</span>
            <input
              className="ui-input"
              placeholder="-y @modelcontextprotocol/server-filesystem /path"
              value={args}
              onChange={(event) => setArgs(event.target.value)}
            />
          </label>
          <label className="ui-field">
            <span className="ui-field__label">环境变量（每行 KEY=VALUE）</span>
            <textarea
              className="ui-input"
              rows={3}
              style={{ resize: 'vertical', fontFamily: 'var(--font-mono)' }}
              placeholder={'GITHUB_TOKEN=ghp_xxx\nDEBUG=true'}
              value={env}
              onChange={(event) => setEnv(event.target.value)}
            />
          </label>
        </>
      ) : (
        <>
          <label className="ui-field">
            <span className="ui-field__label">端点 URL</span>
            <input
              className="ui-input"
              placeholder="https://mcp.example.com/mcp"
              value={url}
              onChange={(event) => setUrl(event.target.value)}
            />
          </label>
          <label className="ui-field">
            <span className="ui-field__label">请求头（每行 KEY: VALUE）</span>
            <textarea
              className="ui-input"
              rows={3}
              style={{ resize: 'vertical', fontFamily: 'var(--font-mono)' }}
              placeholder={'Authorization: Bearer your-token'}
              value={headers}
              onChange={(event) => setHeaders(event.target.value)}
            />
          </label>
        </>
      )}

      {existingSecretHint && (
        <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>{existingSecretHint}</div>
      )}

      <div style={{ display: 'flex', gap: 8 }}>
        <label className="ui-field" style={{ flex: 1 }}>
          <span className="ui-field__label">超时（毫秒）</span>
          <input
            className="ui-input"
            inputMode="numeric"
            value={timeoutMS}
            onChange={(event) => setTimeoutMS(event.target.value)}
          />
        </label>
        <label className="ui-field" style={{ flex: 1 }}>
          <span className="ui-field__label">作用域</span>
          <select
            className="ui-input"
            value={scope}
            onChange={(event) => setScope(event.target.value as 'user' | 'workspace')}
          >
            <option value="user">本机 · 用户</option>
            <option value="workspace">仅指定项目</option>
          </select>
        </label>
      </div>

      {scope === 'workspace' && (
        <label className="ui-field">
          <span className="ui-field__label">绑定项目</span>
          <select
            className="ui-input"
            value={projectID}
            onChange={(event) => setProjectID(event.target.value)}
          >
            <option value="">请选择项目</option>
            {projects.map((project) => (
              <option key={project.id} value={project.id}>
                {project.name} · {project.path}
              </option>
            ))}
          </select>
        </label>
      )}

      <label style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 12 }}>
        <input
          type="checkbox"
          checked={!disabled}
          onChange={(event) => setDisabled(!event.target.checked)}
        />
        启用该服务器
      </label>

      <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
        <button
          type="button"
          className="ui-button ui-button--ghost"
          disabled={testing}
          onClick={handleTest}
        >
          {testing ? '测试中…' : '测试连接'}
        </button>
        {testResult && (
          <span style={{ fontSize: 11, color: 'var(--color-success)' }}>{testResult}</span>
        )}
      </div>
    </FormDialog>
  );
}
