import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import type { ProjectItem } from '../../types';
import { FormDialog } from '../../ui/primitives';

interface ProjectFormDialogProps {
  open: boolean;
  mode: 'create' | 'rename';
  project?: ProjectItem;
  onOpenChange: (open: boolean) => void;
  onSubmit: (name: string, path: string) => Promise<void>;
}

export function ProjectFormDialog({
  open,
  mode,
  project,
  onOpenChange,
  onSubmit,
}: ProjectFormDialogProps) {
  const [name, setName] = useState('');
  const [path, setPath] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName(mode === 'rename' ? project?.name || '' : '');
    setPath(mode === 'create' ? '' : project?.path || '');
    setBusy(false);
    setError(null);
  }, [open, mode, project]);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName) {
      setError('请输入项目名称');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSubmit(trimmedName, path.trim());
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存项目失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDialog
      error={error}
      open={open}
      submitLabel={mode === 'create' ? '创建项目' : '保存'}
      submitting={busy}
      title={mode === 'create' ? '新建项目' : '重命名项目'}
      description={
        mode === 'create'
          ? '项目用于把任务按工作区归类；路径留空时使用默认工作区。'
          : '只修改项目名称，不会移动工作区目录。'
      }
      onOpenChange={onOpenChange}
      onSubmit={handleSubmit}
    >
      <label className="ui-field">
        <span className="ui-field__label">项目名称</span>
        <input
          autoFocus
          className="ui-input"
          placeholder="例如 cofellow"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      {mode === 'create' && (
        <label className="ui-field">
          <span className="ui-field__label">工作区路径（可选）</span>
          <input
            className="ui-input"
            placeholder="留空使用默认工作区"
            value={path}
            onChange={(event) => setPath(event.target.value)}
          />
        </label>
      )}
    </FormDialog>
  );
}

interface BuddyFormDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (name: string, description: string) => Promise<void>;
}

/** 新建伙伴：名字必填，简介可选。创建成功后由调用方打开它的主会话。 */
export function BuddyFormDialog({ open, onOpenChange, onSubmit }: BuddyFormDialogProps) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName('');
    setDescription('');
    setBusy(false);
    setError(null);
  }, [open]);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setError('请输入伙伴名字');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSubmit(trimmed, description.trim());
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建伙伴失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDialog
      description="伙伴有自己的项目、记忆与技能；创建后会自动开一条长期会话。"
      error={error}
      open={open}
      submitLabel="创建"
      submitting={busy}
      title="新建伙伴"
      onOpenChange={onOpenChange}
      onSubmit={handleSubmit}
    >
      <label className="ui-field">
        <span className="ui-field__label">名字</span>
        <input
          autoFocus
          className="ui-input"
          placeholder="例如 小满"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      <label className="ui-field">
        <span className="ui-field__label">简介（可选）</span>
        <input
          className="ui-input"
          placeholder="它负责什么、怎么和你相处"
          value={description}
          onChange={(event) => setDescription(event.target.value)}
        />
      </label>
    </FormDialog>
  );
}
