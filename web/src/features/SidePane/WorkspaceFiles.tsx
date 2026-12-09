import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  File as FileIcon,
  Folder,
  FolderOpen,
  Loader2,
  RefreshCw,
} from 'lucide-react';
import clsx from 'clsx';
import { api } from '../../services/api';
import type { FileNode } from '../../types';
import { IconButton } from '../../ui/primitives';
import './workspace-files.css';

/**
 * 工作区文件浏览器。
 *
 * 树来自 /api/workspace/tree（一次最多 6 层、默认 3 层），点文件再走
 * /api/workspace/file 取正文（服务端限 2MB）。两层分开请求是为了
 * 大仓库不必在打开面板时就拉全文。
 */
export function WorkspaceFiles({ workspaceDir }: { workspaceDir?: string }) {
  const [tree, setTree] = useState<FileNode | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  /** 当前预览的文件；null 表示仍在树视图。 */
  const [preview, setPreview] = useState<{
    path: string;
    content: string;
    size: number;
    truncated: boolean;
  } | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);

  const loadTree = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getWorkspaceTree({
        depth: 4,
        workspace: workspaceDir || undefined,
      });
      setTree(res.root);
      // 顶层目录默认展开：否则一进来只看到一行根目录。
      setExpanded(new Set((res.root.children ?? []).filter((n) => n.isDir).map((n) => n.path)));
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载工作区失败');
    } finally {
      setLoading(false);
    }
  }, [workspaceDir]);

  useEffect(() => {
    setPreview(null);
    setTree(null);
    void loadTree();
  }, [loadTree]);

  const openFile = useCallback(
    async (node: FileNode) => {
      setPreviewLoading(true);
      setError(null);
      try {
        const res = await api.getWorkspaceFile(node.path, workspaceDir || undefined);
        setPreview(res);
      } catch (err) {
        setError(err instanceof Error ? err.message : '读取文件失败');
      } finally {
        setPreviewLoading(false);
      }
    },
    [workspaceDir]
  );

  const toggle = useCallback((path: string) => {
    setExpanded((previous) => {
      const next = new Set(previous);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  }, []);

  const rootName = workspaceDir
    ? workspaceDir.split(/[\\/]+/).filter(Boolean).slice(-2).join('/')
    : '工作区';

  if (preview) {
    return (
      <div className="ws-files">
        <div className="ws-files__bar">
          <IconButton label="返回文件树" onClick={() => setPreview(null)}>
            <ArrowLeft size={14} />
          </IconButton>
          <div className="ws-files__bar-title" title={preview.path}>
            {preview.path}
          </div>
          <span className="ws-files__size">{formatBytes(preview.size)}</span>
        </div>
        <div className="ws-files__content">
          <pre>{preview.content}</pre>
        </div>
        {preview.truncated && (
          <div className="ws-files__notice">文件超过 2MB，只显示前 2MB 内容</div>
        )}
      </div>
    );
  }

  return (
    <div className="ws-files">
      <div className="ws-files__bar">
        <div className="ws-files__bar-title" title={workspaceDir}>
          {rootName}
        </div>
        <IconButton disabled={loading} label="刷新文件树" onClick={() => void loadTree()}>
          {loading ? <Loader2 className="ws-files__spin" size={14} /> : <RefreshCw size={14} />}
        </IconButton>
      </div>

      {error && <div className="ws-files__error">{error}</div>}
      {previewLoading && (
        <div className="ws-files__hint">
          <Loader2 className="ws-files__spin" size={13} /> 正在读取文件…
        </div>
      )}

      <div className="ws-files__tree">
        {tree ? (
          <NodeList
            depth={0}
            expanded={expanded}
            nodes={tree.children ?? []}
            onOpenFile={openFile}
            onToggle={toggle}
          />
        ) : (
          !loading && !error && <div className="ws-files__hint">工作区没有可显示的文件</div>
        )}
      </div>
    </div>
  );
}

function NodeList({
  nodes,
  depth,
  expanded,
  onToggle,
  onOpenFile,
}: {
  nodes: FileNode[];
  depth: number;
  expanded: Set<string>;
  onToggle: (path: string) => void;
  onOpenFile: (node: FileNode) => void;
}) {
  // 目录在前、同类按名称；服务端按 ReadDir 顺序返回，不排序会很乱。
  const sorted = useMemo(
    () =>
      [...nodes].sort((a, b) => {
        if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
        return a.name.localeCompare(b.name);
      }),
    [nodes]
  );

  return (
    <>
      {sorted.map((node) => {
        const isOpen = expanded.has(node.path);
        const children = node.children ?? [];
        return (
          <div key={node.path || node.name}>
            <button
              className={clsx('ws-files__row', node.isDir && 'ws-files__row--dir')}
              onClick={() => (node.isDir ? onToggle(node.path) : onOpenFile(node))}
              style={{ paddingLeft: 8 + depth * 12 }}
              title={node.path}
              type="button"
            >
              <span className="ws-files__caret">
                {node.isDir && children.length > 0 ? (
                  isOpen ? (
                    <ChevronDown size={12} />
                  ) : (
                    <ChevronRight size={12} />
                  )
                ) : null}
              </span>
              {node.isDir ? (
                isOpen ? (
                  <FolderOpen className="ws-files__icon" size={13} />
                ) : (
                  <Folder className="ws-files__icon" size={13} />
                )
              ) : (
                <FileIcon className="ws-files__icon" size={13} />
              )}
              <span className="ws-files__name">{node.name}</span>
            </button>

            {node.isDir && isOpen && children.length > 0 && (
              <NodeList
                depth={depth + 1}
                expanded={expanded}
                nodes={children}
                onOpenFile={onOpenFile}
                onToggle={onToggle}
              />
            )}
          </div>
        );
      })}
    </>
  );
}

function formatBytes(size?: number): string {
  if (!size || size <= 0) return '';
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / 1024 / 1024).toFixed(1)} MB`;
}
