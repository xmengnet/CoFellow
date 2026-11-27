# CoFellow 插件与市场参考

## 插件清单

插件清单写在插件根目录的 `.cofellow-plugin/plugin.json`。`name` 是稳定标识，推荐小写 kebab-case，最长 64 字符；初始版本用 `0.1.0`。

```json
{
  "name": "my-plugin",
  "version": "0.1.0",
  "description": "这个插件实际提供的能力",
  "author": { "name": "Your team" },
  "skills": "./skills"
}
```

可选组件：

| 字段 | 形态 | 说明 |
|---|---|---|
| `skills` | 目录或数组 | 扫描 `<dir>/<skill>/SKILL.md`；目录下直接有 SKILL.md 时按单个技能加载 |
| `commands` | 目录或数组 | `commands/*.md`，投影为 `<plugin>:<command>`；正文里的 `$ARGUMENTS` 会被替换 |
| `agents` | 目录或数组 | 子智能体定义 |
| `hooks` | 对象或路径 | 内联定义，或 `hooks/hooks.json` |
| `mcpServers` | 对象 | 内联 server 配置；也支持插件根的 `.mcp.json` / `mcp.json` 自动合并 |

只声明真实存在的资源，路径不得越出插件根。`${...}` 占位符会在启动 MCP / 执行 Hooks 前展开：

- `${COFELLOW_PLUGIN_ROOT}`、`${COFELLOW_PLUGIN_DATA}`、`${COFELLOW_PROJECT_DIR}`
- 兼容旧生态：`${CLAUDE_PLUGIN_ROOT}`、`${ZCODE_PLUGIN_ROOT}`、`${PLUGIN_ROOT}`、`${CLAUDE_PROJECT_DIR}`
- 用户配置：`${user_config.<key>}`

`userConfig` 里声明需要用户填写的字段（`type`、`default`、`description`、`sensitive`），设置页会渲染成配置项；密钥走这里，不要写进源码。

技能是 `<name>/SKILL.md` + YAML frontmatter（`name`、`description` 必填）。描述要写清「做什么」和「什么时候触发」，这是模型判断是否加载技能的主要依据。

## 兼容格式

同一目录下还可以识别 `.zcode-plugin/plugin.json`、`.claude-plugin/plugin.json`、`.codex-plugin/plugin.json` 与根级 `plugin.json`。多份并存时 `.cofellow-plugin` 优先。为 CoFellow 新写的插件请用自有格式。

## 市场清单

本地开发市场放在市场根目录，候选位置按优先级：

1. `<root>/.cofellow-plugin/marketplace.json`
2. `<root>/.claude-plugin/marketplace.json`
3. `<root>/marketplace.json`

条目 `source` 相对市场根解析：

```json
{
  "name": "my-market",
  "plugins": [
    {
      "name": "my-plugin",
      "source": "./plugins/my-plugin",
      "version": "0.1.0",
      "description": "这个插件实际提供的能力",
      "displayName": "My Plugin",
      "displayName_i18n": { "zh-CN": "我的插件" },
      "description_i18n": { "zh-CN": "这个插件实际提供的能力" },
      "category": "productivity"
    }
  ]
}
```

- 展示信息（`displayName`、`description_i18n`、`category`、图标）属于市场条目，不写进插件清单。
- 常用 `category`：`developer-tools`、`productivity`、`utilities`、`legal`、`template`、`finance`、`other`。
- 图标用可访问的 HTTPS 地址；没有就省略，不要编造。
- 条目版本与描述必须和插件清单一致；更新时两处一起改。

推荐的开发布局：

```text
<workspace>/plugins/
  marketplace.json          name: dev-<workspace 名或简短标识>
  my-plugin/
    .cofellow-plugin/plugin.json
    skills/my-plugin/SKILL.md
```

清单里的 `source` 就是 `./my-plugin`。生成这个文件不等于注册或安装了插件，后续步骤见 [安装与更新](installing-and-updating.md)。
