import React, { useState, useMemo, useEffect } from 'react';
import {
  Plus,
  Search,
  Pin,
  Trash2,
  Edit2,
  MoreVertical,
  FolderGit2,
  ChevronsUpDown,
  Check,
  Layers,
  Sparkles,
  FolderPlus,
  Loader2,
} from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import { api } from '../../services/api';
import { SessionMeta, SessionSearchHit } from '../../types';

export const Sidebar: React.FC = () => {
  const sessions = useAppStore((s) => s.sessions);
  const backendProjects = useAppStore((s) => s.projects);
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const searchQuery = useAppStore((s) => s.searchQuery);
  const setSearchQuery = useAppStore((s) => s.setSearchQuery);
  const selectSession = useAppStore((s) => s.selectSession);
  const createSession = useAppStore((s) => s.createSession);
  const createProject = useAppStore((s) => s.createProject);
  const deleteSession = useAppStore((s) => s.deleteSession);
  const updateSessionMeta = useAppStore((s) => s.updateSessionMeta);

  const [selectedProjectId, setSelectedProjectId] = useState<string>('__ALL__');
  const [projectPickerOpen, setProjectPickerOpen] = useState<boolean>(false);
  const [menuSessionId, setMenuSessionId] = useState<string | null>(null);

  // 跨会话检索（含历史正文命中）：非空关键字时走后端 SQLite 检索，覆盖未加载/已归档会话。
  const [searchHits, setSearchHits] = useState<SessionSearchHit[]>([]);
  const [searching, setSearching] = useState<boolean>(false);
  const searchMode = searchQuery.trim().length > 0;

  useEffect(() => {
    const keyword = searchQuery.trim();
    if (!keyword) {
      setSearchHits([]);
      setSearching(false);
      return;
    }

    let cancelled = false;
    setSearching(true);
    const timer = setTimeout(async () => {
      try {
        const hits = await api.searchSessions(keyword, 30);
        if (!cancelled) setSearchHits(hits);
      } catch {
        if (!cancelled) setSearchHits([]);
      } finally {
        if (!cancelled) setSearching(false);
      }
    }, 260);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [searchQuery]);

  // 1. 动态融合后端已保存项目 + 会话推导项目，并统计每个项目的会话数
  const projects = useMemo(() => {
    const map = new Map<string, { id: string; name: string; path?: string; count: number }>();

    // 先推入后端持久化项目
    backendProjects.forEach((p) => {
      map.set(p.id, { id: p.id, name: p.name, path: p.path, count: 0 });
    });

    // 统计各会话并补齐未持久化的工作区项目
    sessions.forEach((s) => {
      let matchedKey = '';
      if (s.projectId && map.has(s.projectId)) {
        matchedKey = s.projectId;
      } else {
        const fallbackName =
          s.projectId ||
          (s.workspacePath ? s.workspacePath.split('/').pop() : '') ||
          '独立任务';
        for (const [key, item] of map.entries()) {
          if (item.name === fallbackName || item.id === fallbackName) {
            matchedKey = key;
            break;
          }
        }
        if (!matchedKey) {
          matchedKey = fallbackName;
          map.set(fallbackName, { id: fallbackName, name: fallbackName, count: 0 });
        }
      }
      const existing = map.get(matchedKey);
      if (existing) {
        existing.count += 1;
      }
    });

    return Array.from(map.values());
  }, [backendProjects, sessions]);

  // 2. 项目与搜索双重过滤
  const filteredSessions = useMemo(() => {
    return sessions.filter((s) => {
      const pid =
        s.projectId ||
        (s.workspacePath ? s.workspacePath.split('/').pop() : '') ||
        '独立任务';
      let matchProject = selectedProjectId === '__ALL__';
      if (!matchProject) {
        if (s.projectId === selectedProjectId) {
          matchProject = true;
        } else {
          const selectedItem = projects.find((p) => p.id === selectedProjectId);
          if (selectedItem && (selectedItem.name === pid || selectedItem.id === pid)) {
            matchProject = true;
          }
        }
      }
      const matchSearch =
        !searchQuery.trim() ||
        (s.title || '').toLowerCase().includes(searchQuery.toLowerCase());
      return matchProject && matchSearch;
    });
  }, [sessions, projects, selectedProjectId, searchQuery]);

  const pinnedList = filteredSessions.filter((s) => s.pinned);
  const regularList = filteredSessions.filter((s) => !s.pinned);

  const currentProjectName = useMemo(() => {
    if (selectedProjectId === '__ALL__') return '全部会话';
    const found = projects.find((p) => p.id === selectedProjectId);
    return found ? found.name : selectedProjectId;
  }, [projects, selectedProjectId]);

  const handleCreate = async () => {
    try {
      let wsPath = '';
      let projId: string | undefined = undefined;
      if (selectedProjectId !== '__ALL__' && selectedProjectId !== '独立任务') {
        const found = projects.find((p) => p.id === selectedProjectId);
        if (found) {
          projId = found.id.startsWith('proj_') ? found.id : undefined;
          wsPath = found.path || '';
        }
      }
      await createSession('新任务', wsPath, projId);
    } catch (err: any) {
      alert(`创建失败: ${err.message}`);
    }
  };

  const handleCreateProject = async () => {
    const name = prompt('请输入新项目名称:');
    if (!name || !name.trim()) return;
    const defaultPath = `/home/dev/VSCode/ZCode/apps/${name.trim()}`;
    const path = prompt('请输入项目工作区根目录绝对路径 (默认使用推荐路径):', defaultPath);
    try {
      const created = await createProject(name.trim(), path ? path.trim() : undefined);
      setSelectedProjectId(created.id);
      setProjectPickerOpen(false);
    } catch (err: any) {
      alert(`创建项目失败: ${err.message}`);
    }
  };

  const handleRename = (id: string, currentTitle: string) => {
    const newTitle = prompt('重命名会话', currentTitle);
    if (newTitle && newTitle.trim()) {
      updateSessionMeta(id, { title: newTitle.trim() });
    }
    setMenuSessionId(null);
  };

  const handleTogglePin = (id: string, pinned: boolean) => {
    updateSessionMeta(id, { pinned: !pinned });
    setMenuSessionId(null);
  };

  const handleDelete = (id: string, title: string) => {
    if (confirm(`确定要删除「${title || '该会话'}」吗？`)) {
      deleteSession(id);
    }
    setMenuSessionId(null);
  };

  // 格式化时间
  const formatTime = (timeStr?: string): string => {
    if (!timeStr) return '';
    try {
      const d = new Date(timeStr);
      const now = new Date();
      if (d.toDateString() === now.toDateString()) {
        return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      }
      return `${d.getMonth() + 1}/${d.getDate()}`;
    } catch {
      return '';
    }
  };

  return (
    <div
      style={{
        width: 'var(--sidebar-width)',
        height: '100%',
        backgroundColor: 'var(--color-bg-container)',
        borderRight: '1px solid var(--color-border)',
        display: 'flex',
        flexDirection: 'column',
        flexShrink: 0,
        position: 'relative',
        userSelect: 'none',
      }}
    >
      {/* 顶部 ProjectSelector 切换下拉器 (严格对齐 LobeHub SidebarHeaderSelect) */}
      <div
        style={{
          height: 'var(--header-height)',
          padding: '0 12px',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          borderBottom: '1px solid var(--color-border)',
          gap: 8,
          position: 'relative',
        }}
      >
        <button
          onClick={() => setProjectPickerOpen(!projectPickerOpen)}
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 8px',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'transparent',
            flex: 1,
            minWidth: 0,
            textAlign: 'left',
          }}
          title="切换项目空间"
        >
          <div
            style={{
              width: 24,
              height: 24,
              borderRadius: 'var(--radius-xs)',
              backgroundColor: 'var(--color-primary-bg)',
              color: 'var(--color-primary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              flexShrink: 0,
            }}
          >
            {selectedProjectId === '__ALL__' ? (
              <Layers size={14} />
            ) : (
              <FolderGit2 size={14} />
            )}
          </div>

          <span
            style={{
              fontSize: 13,
              fontWeight: 600,
              color: 'var(--color-text)',
              whiteSpace: 'nowrap',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              flex: 1,
            }}
          >
            {currentProjectName}
          </span>

          <ChevronsUpDown size={14} color="var(--color-text-tertiary)" />
        </button>

        {/* 新建对话按钮 */}
        <button
          onClick={handleCreate}
          style={{
            width: 28,
            height: 28,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: 'var(--color-primary-bg)',
            color: 'var(--color-primary)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            flexShrink: 0,
          }}
          title="新建任务会话"
        >
          <Plus size={15} />
        </button>

        {/* 项目选择浮层 Popover */}
        {projectPickerOpen && (
          <div
            onClick={(e) => e.stopPropagation()}
            style={{
              position: 'absolute',
              top: 'var(--header-height)',
              left: 10,
              zIndex: 70,
              width: 250,
              backgroundColor: 'var(--color-bg-elevated)',
              border: '1px solid var(--color-border)',
              borderRadius: 'var(--radius-md)',
              boxShadow: 'var(--shadow-lg)',
              padding: 6,
            }}
          >
            <div
              style={{
                fontSize: 11,
                fontWeight: 600,
                color: 'var(--color-text-tertiary)',
                padding: '4px 8px',
                borderBottom: '1px solid var(--color-border-secondary)',
                marginBottom: 4,
              }}
            >
              项目与工作区筛选
            </div>

            <button
              onClick={() => {
                setSelectedProjectId('__ALL__');
                setProjectPickerOpen(false);
              }}
              style={{
                width: '100%',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                padding: '7px 8px',
                borderRadius: 'var(--radius-sm)',
                backgroundColor:
                  selectedProjectId === '__ALL__'
                    ? 'var(--color-bg-container-secondary)'
                    : 'transparent',
                color:
                  selectedProjectId === '__ALL__'
                    ? 'var(--color-primary)'
                    : 'var(--color-text)',
                fontSize: 12.5,
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <Layers size={13} />
                <span>全部会话</span>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
                <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                  {sessions.length}
                </span>
                {selectedProjectId === '__ALL__' && <Check size={12} />}
              </div>
            </button>

            {projects.map((p) => {
              const isSelected = selectedProjectId === p.id;
              return (
                <button
                  key={p.id}
                  onClick={() => {
                    setSelectedProjectId(p.id);
                    setProjectPickerOpen(false);
                  }}
                  style={{
                    width: '100%',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    padding: '7px 8px',
                    borderRadius: 'var(--radius-sm)',
                    backgroundColor: isSelected
                      ? 'var(--color-bg-container-secondary)'
                      : 'transparent',
                    color: isSelected
                      ? 'var(--color-primary)'
                      : 'var(--color-text)',
                    fontSize: 12.5,
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                    <FolderGit2 size={13} style={{ flexShrink: 0 }} />
                    <span
                      style={{
                        textOverflow: 'ellipsis',
                        overflow: 'hidden',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {p.name}
                    </span>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                    <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                      {p.count}
                    </span>
                    {isSelected && <Check size={12} />}
                  </div>
                </button>
              );
            })}

            {/* 新建项目按钮 */}
            <div
              style={{
                borderTop: '1px solid var(--color-border-secondary)',
                marginTop: 4,
                paddingTop: 4,
              }}
            >
              <button
                onClick={handleCreateProject}
                style={{
                  width: '100%',
                  display: 'flex',
                  alignItems: 'center',
                  gap: 6,
                  padding: '7px 8px',
                  borderRadius: 'var(--radius-sm)',
                  color: 'var(--color-primary)',
                  fontSize: 12,
                  fontWeight: 500,
                }}
              >
                <FolderPlus size={13} />
                <span>新建项目空间...</span>
              </button>
            </div>
          </div>
        )}
      </div>

      {/* 搜索框 */}
      <div style={{ padding: '8px 12px 6px 12px' }}>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            backgroundColor: 'var(--color-bg-container-secondary)',
            border: '1px solid var(--color-border)',
            borderRadius: 'var(--radius-md)',
            padding: '5px 8px',
            fontSize: 12,
          }}
        >
          <Search size={13} color="var(--color-text-tertiary)" />
          <input
            type="text"
            placeholder="搜索任务或会话..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            style={{ width: '100%', fontSize: 12 }}
          />
        </div>
      </div>

      {/* 会话列表区域 */}
      <div
        style={{
          flex: 1,
          overflowY: 'auto',
          padding: '4px 8px 16px 8px',
          display: 'flex',
          flexDirection: 'column',
          gap: 2,
        }}
      >
        {searchMode && (
          <div>
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                fontSize: 10,
                fontWeight: 600,
                color: 'var(--color-text-tertiary)',
                padding: '4px 6px',
                textTransform: 'uppercase',
                letterSpacing: '0.05em',
              }}
            >
              <span>检索结果</span>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                {searching && <Loader2 size={10} className="animate-spin" />}
                {searchHits.length}
              </span>
            </div>

            {searchHits.map((hit) => {
              const isActive = hit.id === activeSessionId;
              return (
                <div
                  key={hit.id}
                  onClick={() => selectSession(hit.id)}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 'var(--radius-md)',
                    backgroundColor: isActive
                      ? 'var(--color-bg-container-secondary)'
                      : 'transparent',
                    border: `1px solid ${isActive ? 'var(--color-border)' : 'transparent'}`,
                    cursor: 'pointer',
                    marginBottom: 2,
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                    <span
                      style={{
                        fontSize: 9.5,
                        fontWeight: 600,
                        padding: '0 4px',
                        borderRadius: 'var(--radius-xs)',
                        color:
                          hit.matchedIn === 'title'
                            ? 'var(--color-primary)'
                            : 'var(--color-warning)',
                        backgroundColor:
                          hit.matchedIn === 'title'
                            ? 'var(--color-primary-bg)'
                            : 'var(--color-warning-bg)',
                        flexShrink: 0,
                      }}
                    >
                      {hit.matchedIn === 'title' ? '标题' : '正文'}
                    </span>
                    <span
                      style={{
                        fontSize: 12.5,
                        fontWeight: isActive ? 600 : 500,
                        whiteSpace: 'nowrap',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                      }}
                    >
                      {hit.title || '未命名会话'}
                    </span>
                  </div>

                  {hit.snippet && hit.matchedIn === 'body' && (
                    <div
                      style={{
                        marginTop: 4,
                        fontSize: 11,
                        lineHeight: 1.5,
                        color: 'var(--color-text-tertiary)',
                        display: '-webkit-box',
                        WebkitLineClamp: 2,
                        WebkitBoxOrient: 'vertical',
                        overflow: 'hidden',
                      }}
                    >
                      {hit.snippet}
                    </div>
                  )}

                  <div
                    style={{
                      marginTop: 4,
                      display: 'flex',
                      gap: 8,
                      fontSize: 10,
                      color: 'var(--color-text-tertiary)',
                    }}
                  >
                    {hit.projectId && <span>{hit.projectId}</span>}
                    <span>{hit.messageCount || 0} 轮</span>
                  </div>
                </div>
              );
            })}

            {!searching && searchHits.length === 0 && (
              <div
                style={{
                  padding: '32px 16px',
                  textAlign: 'center',
                  color: 'var(--color-text-tertiary)',
                  fontSize: 12,
                }}
              >
                没有匹配「{searchQuery.trim()}」的会话
              </div>
            )}
          </div>
        )}

        {!searchMode && pinnedList.length > 0 && (
          <div style={{ marginBottom: 6 }}>
            <div
              style={{
                fontSize: 10,
                fontWeight: 600,
                color: 'var(--color-text-tertiary)',
                padding: '4px 6px',
                textTransform: 'uppercase',
                letterSpacing: '0.05em',
              }}
            >
              置顶任务
            </div>
            {pinnedList.map((s) => renderSessionRow(s))}
          </div>
        )}

        {!searchMode && regularList.length > 0 && (
          <div>
            {pinnedList.length > 0 && (
              <div
                style={{
                  fontSize: 10,
                  fontWeight: 600,
                  color: 'var(--color-text-tertiary)',
                  padding: '4px 6px',
                  textTransform: 'uppercase',
                  letterSpacing: '0.05em',
                }}
              >
                近期会话
              </div>
            )}
            {regularList.map((s) => renderSessionRow(s))}
          </div>
        )}

        {!searchMode && filteredSessions.length === 0 && (
          <div
            style={{
              padding: '36px 16px',
              textAlign: 'center',
              color: 'var(--color-text-tertiary)',
              fontSize: 12,
            }}
          >
            暂无匹配的任务会话
          </div>
        )}
      </div>
    </div>
  );

  // 渲染双行富文本会话行
  function renderSessionRow(session: SessionMeta) {
    const isActive = session.id === activeSessionId;
    const isMenuOpen = menuSessionId === session.id;

    // 清洗标题中的项目前缀 (例如 "zcode-go · 你好" -> "你好")
    let displayTitle = session.title || '新对话';
    let projectTag = session.projectId || '';
    if (displayTitle.includes(' · ')) {
      const parts = displayTitle.split(' · ');
      if (!projectTag) projectTag = parts[0];
      displayTitle = parts.slice(1).join(' · ');
    }

    return (
      <div
        key={session.id}
        onClick={() => selectSession(session.id)}
        style={{
          padding: '8px 10px',
          borderRadius: 'var(--radius-md)',
          backgroundColor: isActive
            ? 'var(--color-bg-container-secondary)'
            : 'transparent',
          border: isActive
            ? '1px solid var(--color-border)'
            : '1px solid transparent',
          cursor: 'pointer',
          position: 'relative',
          display: 'flex',
          flexDirection: 'column',
          gap: 4,
          transition: 'all 0.15s ease',
        }}
      >
        {/* 第一行：项目小标 + 会话主标题 + 时间 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 6,
          }}
        >
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 5,
              minWidth: 0,
              flex: 1,
            }}
          >
            {projectTag && (
              <span
                style={{
                  fontSize: 10,
                  fontWeight: 600,
                  padding: '1px 4px',
                  borderRadius: 'var(--radius-xs)',
                  backgroundColor: 'var(--color-primary-bg)',
                  color: 'var(--color-primary)',
                  whiteSpace: 'nowrap',
                  flexShrink: 0,
                }}
              >
                {projectTag}
              </span>
            )}

            <span
              style={{
                fontSize: 12.5,
                fontWeight: isActive ? 600 : 500,
                color: isActive ? 'var(--color-text)' : 'var(--color-text-secondary)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {displayTitle}
            </span>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
            {session.pinned && (
              <Pin size={11} color="var(--color-primary)" fill="currentColor" />
            )}
            <span
              style={{
                fontSize: 10,
                color: 'var(--color-text-tertiary)',
                whiteSpace: 'nowrap',
              }}
            >
              {formatTime(session.updatedAt)}
            </span>
          </div>
        </div>

        {/* 第二行：消息数 / 模型标识 + 悬浮菜单按钮 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            fontSize: 11,
            color: 'var(--color-text-tertiary)',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <span>{session.messageCount || 0} 轮</span>
            {session.modelId && (
              <span
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 2,
                  color: 'var(--color-text-secondary)',
                }}
              >
                <Sparkles size={10} color="var(--color-primary)" />
                {session.modelId.split('/').pop()}
              </span>
            )}
          </div>

          {/* 更多菜单按钮 */}
          <button
            onClick={(e) => {
              e.stopPropagation();
              setMenuSessionId(isMenuOpen ? null : session.id);
            }}
            style={{
              padding: 2,
              borderRadius: 'var(--radius-xs)',
              color: 'var(--color-text-tertiary)',
            }}
          >
            <MoreVertical size={13} />
          </button>
        </div>

        {/* 弹出菜单 */}
        {isMenuOpen && (
          <div
            onClick={(e) => e.stopPropagation()}
            style={{
              position: 'absolute',
              right: 6,
              top: 32,
              zIndex: 80,
              backgroundColor: 'var(--color-bg-elevated)',
              border: '1px solid var(--color-border)',
              borderRadius: 'var(--radius-md)',
              boxShadow: 'var(--shadow-lg)',
              padding: 4,
              display: 'flex',
              flexDirection: 'column',
              minWidth: 120,
            }}
          >
            <button
              onClick={() => handleRename(session.id, displayTitle)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '6px 10px',
                fontSize: 12,
                borderRadius: 'var(--radius-xs)',
                textAlign: 'left',
                color: 'var(--color-text)',
              }}
            >
              <Edit2 size={12} />
              重命名
            </button>
            <button
              onClick={() => handleTogglePin(session.id, !!session.pinned)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '6px 10px',
                fontSize: 12,
                borderRadius: 'var(--radius-xs)',
                textAlign: 'left',
                color: 'var(--color-text)',
              }}
            >
              <Pin size={12} />
              {session.pinned ? '取消置顶' : '置顶'}
            </button>
            <div style={{ height: 1, backgroundColor: 'var(--color-border)', margin: '4px 0' }} />
            <button
              onClick={() => handleDelete(session.id, displayTitle)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '6px 10px',
                fontSize: 12,
                borderRadius: 'var(--radius-xs)',
                textAlign: 'left',
                color: 'var(--color-error)',
              }}
            >
              <Trash2 size={12} />
              删除
            </button>
          </div>
        )}
      </div>
    );
  }
};
