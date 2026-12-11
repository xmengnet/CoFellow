// 导航与设置清单的唯一来源（以手机端为准）。
//
// 背景：Web 以前把「自动化 / 使用统计 / 长期记忆 / 知识库 / 归档任务 / 插件市场」
// 放在侧栏顶层，手机端则把这些能力收进「设置」的子页；两端的标签、顺序、
// 分组都各写了一份。现在 Web 改成手机端的结构，并把清单抽到这里：
//
//   - Web：Sidebar 只保留「新建任务 + 会话列表」，设置页按 SETTINGS_GROUPS 渲染；
//   - 手机：settings/index.tsx 也按同一份清单渲染。
//
// 这里只描述「有哪些入口、怎么分组、叫什么」，不描述图标怎么画、路由怎么走：
// icon 是 iconKey（各端映射到自己的图标库），target 是页面标识（各端映射路由）。

/** 设置目标页：与两端的页面/视图一一对应。 */
export type SettingsTarget =
  | 'appearance'
  | 'notifications'
  | 'model'
  | 'skills'
  | 'plugins'
  | 'memory'
  | 'knowledge'
  | 'automations'
  | 'usage'
  | 'archives'
  | 'instructions'
  | 'mcp'
  | 'market';

/** 端标识：用于只出现在某一端的入口（目前只有 Web 的高级能力）。 */
export type Platform = 'web' | 'mobile';

export interface SettingsEntry {
  /** 稳定 id：React key / 测试断言用。 */
  id: string;
  label: string;
  description: string;
  /** 图标 key；两端各自映射（lucide-react / lucide-react-native）。 */
  icon: string;
  target: SettingsTarget;
  /** 省略表示两端都有。 */
  platforms?: Platform[];
}

export interface SettingsGroup {
  id: string;
  title: string;
  entries: SettingsEntry[];
  platforms?: Platform[];
}

/** 设置页分组（顺序即展示顺序）。设备/连接由各端自己补在最前面。 */
export const SETTINGS_GROUPS: SettingsGroup[] = [
  {
    id: 'preferences',
    title: '偏好',
    entries: [
      {
        id: 'appearance',
        label: '外观',
        description: '主题与聊天/代码字号',
        icon: 'palette',
        target: 'appearance',
      },
      {
        id: 'notifications',
        label: '通知',
        description: '完成、失败或需要确认时提醒',
        icon: 'bell',
        target: 'notifications',
      },
    ],
  },
  {
    id: 'agent',
    title: 'Agent',
    entries: [
      {
        id: 'model',
        label: '默认模型',
        description: '新建会话使用的模型与思考档位',
        icon: 'cpu',
        target: 'model',
      },
      {
        id: 'skills',
        label: '技能',
        description: '查看已装载技能并启停用户级技能',
        icon: 'sparkles',
        target: 'skills',
      },
      {
        id: 'plugins',
        label: '插件',
        description: '已安装插件与全局启停',
        icon: 'plug',
        target: 'plugins',
      },
      {
        id: 'memory',
        label: '记忆',
        description: '工作区记忆开关、自动召回与条目浏览',
        icon: 'brain',
        target: 'memory',
      },
      {
        id: 'knowledge',
        label: '知识库',
        description: '导入资料供模型检索',
        icon: 'book-open',
        target: 'knowledge',
      },
      {
        id: 'automations',
        label: '自动化',
        description: '定时任务、暂停/恢复与运行历史',
        icon: 'calendar-clock',
        target: 'automations',
      },
    ],
  },
  {
    id: 'data',
    title: '数据',
    entries: [
      {
        id: 'usage',
        label: '使用统计',
        description: 'Token、缓存命中率、模型与工具用量',
        icon: 'chart-bar',
        target: 'usage',
      },
      {
        id: 'archives',
        label: '归档任务',
        description: '恢复或永久删除已归档的任务',
        icon: 'archive',
        target: 'archives',
      },
    ],
  },
  {
    id: 'advanced',
    title: '高级',
    // Web 独有的能力：手机端（RN）暂未实现，等 Web 成为手机入口后自然可用。
    platforms: ['web'],
    entries: [
      {
        id: 'instructions',
        label: '个性化指令',
        description: '每轮对话注入系统提示词的 AGENTS 正文',
        icon: 'scroll-text',
        target: 'instructions',
      },
      {
        id: 'mcp',
        label: 'MCP 服务器',
        description: '查看、重连与停用 MCP 服务器',
        icon: 'server',
        target: 'mcp',
      },
      {
        id: 'market',
        label: '插件市场',
        description: '浏览市场、安装与管理插件',
        icon: 'store',
        target: 'market',
      },
    ],
  },
];

/** 主操作：与手机会话列表页的「新建任务」一致。 */
export const PRIMARY_ACTIONS: Array<{
  id: string;
  label: string;
  icon: string;
}> = [{ id: 'new-task', label: '新建任务', icon: 'square-pen' }];

/** 过滤出某端可见的分组与条目（不修改原数组）。 */
export function settingsGroupsFor(platform: Platform): SettingsGroup[] {
  return SETTINGS_GROUPS.filter(
    (group) => !group.platforms || group.platforms.includes(platform)
  ).map((group) => ({
    ...group,
    entries: group.entries.filter(
      (entry) => !entry.platforms || entry.platforms.includes(platform)
    ),
  }));
}
