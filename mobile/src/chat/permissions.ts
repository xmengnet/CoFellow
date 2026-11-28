// 审批权限档位：与桌面 availableModes 对齐。
//
// 计划模式是另一个独立开关（桌面在面板首行用方框勾选），不属于这三档，
// 手机端暂不做；没有显式 permissionMode 时按文档默认值 build 回退。

export type PermissionMode = 'build' | 'guarded' | 'yolo';

export interface PermissionModeOption {
  key: PermissionMode;
  label: string;
  description: string;
}

/** 顺序即菜单顺序：越靠前越保守（与桌面一致）。 */
export const PERMISSION_MODES: PermissionModeOption[] = [
  { key: 'build', label: '变更前确认', description: '改文件前先问我' },
  { key: 'guarded', label: '自主模式', description: '在有风险时询问' },
  { key: 'yolo', label: '完全访问', description: '减少确认次数' },
];

/** 与 config.DefaultPermissionMode 保持一致。 */
export const DEFAULT_PERMISSION_MODE: PermissionMode = 'build';

/** permissionModeOption 查档位；未知/空值回落到默认档位，不抛错。 */
export function permissionModeOption(mode?: string | null): PermissionModeOption {
  return PERMISSION_MODES.find((m) => m.key === mode) ?? PERMISSION_MODES[0];
}

/** 完全访问是高权限档位：切换前需要二次确认。 */
export function isRiskyPermissionMode(mode?: string | null): boolean {
  return mode === 'yolo';
}
