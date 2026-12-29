package adapter

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/acp"
)

// toolSpec 描述一个工具在 ACP 里的呈现方式。
//
// 为什么需要这张表：内核的 tool.start/tool.end 事件只有 name/input/output，
// 而 ACP 要求 kind（图标与展示分类）、title（人类可读）、locations（文件位置）。
// 这些是纯展示信息，不该污染内核事件，所以放在适配层。
type toolSpec struct {
	kind  string
	title func(in map[string]any) string
	locs  func(in map[string]any) []acp.ToolCallLocation
}

// specFor 返回工具名的呈现规格。未登记的工具按 other + 工具名兜底。
func specFor(name string) toolSpec {
	if spec, ok := toolSpecs[name]; ok {
		return spec
	}
	// MCP 工具名形如 mcp__<server>__<tool>。
	if strings.HasPrefix(name, "mcp__") {
		parts := strings.SplitN(strings.TrimPrefix(name, "mcp__"), "__", 2)
		if len(parts) == 2 {
			server, tool := parts[0], parts[1]
			return toolSpec{
				kind:  acp.ToolKindOther,
				title: func(map[string]any) string { return server + ": " + tool },
			}
		}
	}
	return toolSpec{
		kind:  acp.ToolKindOther,
		title: func(map[string]any) string { return name },
	}
}

// fileLoc 从入参里取文件路径，生成一个 location。
func fileLoc(in map[string]any) []acp.ToolCallLocation {
	if p := strField(in, "file_path"); p != "" {
		return []acp.ToolCallLocation{{Path: p}}
	}
	return nil
}

// dirLoc 从入参里取搜索起点目录（glob/grep 的 path 字段）。
func dirLoc(in map[string]any) []acp.ToolCallLocation {
	if p := strField(in, "path"); p != "" {
		return []acp.ToolCallLocation{{Path: p}}
	}
	return nil
}

// strField 读一个字符串字段。
func strField(in map[string]any, key string) string {
	if in == nil {
		return ""
	}
	if v, ok := in[key].(string); ok {
		return v
	}
	return ""
}

// shortPath 把绝对路径缩成「父目录/文件名」，让标题不至于太长。
func shortPath(p string) string {
	if p == "" {
		return ""
	}
	dir, file := filepath.Split(p)
	if file == "" {
		return p
	}
	parent := filepath.Base(filepath.Clean(dir))
	if parent == "." || parent == string(filepath.Separator) || parent == "" {
		return file
	}
	return parent + "/" + file
}

// truncate 按字符截断，避免标题过长撑爆客户端 UI。
func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// firstLine 取首行并截断，用于 bash 命令标题。
func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return truncate(strings.TrimSpace(s), max)
}

// toolSpecs 是内置工具的呈现表。
//
// 新增内置工具时必须在这里登记：TestToolSpecs_CoverBuiltinTools 会检查
// 已知工具名是否都有专属规格（未登记会退化成 other + 工具名，图标与分类都不对）。
var toolSpecs = map[string]toolSpec{
	"read": {
		kind:  acp.ToolKindRead,
		title: func(in map[string]any) string { return "读取 " + shortPath(strField(in, "file_path")) },
		locs:  fileLoc,
	},
	"write": {
		kind:  acp.ToolKindEdit,
		title: func(in map[string]any) string { return "写入 " + shortPath(strField(in, "file_path")) },
		locs:  fileLoc,
	},
	"edit": {
		kind:  acp.ToolKindEdit,
		title: func(in map[string]any) string { return "编辑 " + shortPath(strField(in, "file_path")) },
		locs:  fileLoc,
	},
	"diff": {
		// diff 工具只计算并展示差异，不写文件：按 read 呈现，
		// 否则编辑器会给它画一个「编辑」图标，误导用户以为文件被改了。
		kind:  acp.ToolKindRead,
		title: func(in map[string]any) string { return "比较差异 " + shortPath(strField(in, "file_path")) },
		locs:  fileLoc,
	},
	"bash": {
		kind: acp.ToolKindExecute,
		title: func(in map[string]any) string {
			cmd := firstLine(strField(in, "command"), 60)
			if cmd == "" {
				return "执行命令"
			}
			return "执行 " + cmd
		},
	},
	"glob": {
		kind: acp.ToolKindSearch,
		title: func(in map[string]any) string {
			return "查找文件 " + truncate(strField(in, "pattern"), 40)
		},
		locs: dirLoc,
	},
	"grep": {
		kind: acp.ToolKindSearch,
		title: func(in map[string]any) string {
			return "搜索 " + truncate(strField(in, "pattern"), 40)
		},
		locs: dirLoc,
	},
	"TodoWrite": {
		kind:  acp.ToolKindThink,
		title: func(map[string]any) string { return "更新待办" },
	},
	"TodoRead": {
		kind:  acp.ToolKindThink,
		title: func(map[string]any) string { return "读取待办" },
	},
	"ReadSession": {
		kind: acp.ToolKindRead,
		title: func(in map[string]any) string {
			if id := strField(in, "session_id"); id != "" {
				return "读取会话 " + truncate(id, 24)
			}
			return "读取会话"
		},
	},
	"web_fetch": {
		kind: acp.ToolKindFetch,
		title: func(in map[string]any) string {
			return "抓取 " + truncate(strField(in, "url"), 60)
		},
	},
	"WebSearch": {
		kind: acp.ToolKindFetch,
		title: func(in map[string]any) string {
			return "搜索网页 " + truncate(strField(in, "query"), 40)
		},
	},
	"browser": {
		kind: acp.ToolKindFetch,
		title: func(in map[string]any) string {
			if a := strField(in, "action"); a != "" {
				return "浏览器 " + a
			}
			return "浏览器"
		},
	},
	"browser_act": {
		kind: acp.ToolKindFetch,
		title: func(in map[string]any) string {
			if a := strField(in, "action"); a != "" {
				return "浏览器操作 " + a
			}
			return "浏览器操作"
		},
	},
	"ToolSearch": {
		kind: acp.ToolKindSearch,
		title: func(in map[string]any) string {
			return "检索工具 " + truncate(strField(in, "query"), 40)
		},
	},
	"kb_search": {
		kind:  acp.ToolKindSearch,
		title: func(map[string]any) string { return "检索知识库" },
	},
	"kb_read": {
		kind:  acp.ToolKindRead,
		title: func(map[string]any) string { return "读取知识库条目" },
	},
	"kb_list": {
		kind:  acp.ToolKindSearch,
		title: func(map[string]any) string { return "列出知识库" },
	},
	"kb_manage": {
		kind:  acp.ToolKindEdit,
		title: func(map[string]any) string { return "管理知识库" },
	},
	"EnterPlanMode": {
		kind:  acp.ToolKindSwitchMode,
		title: func(map[string]any) string { return "进入计划模式" },
	},
	"ExitPlanMode": {
		kind:  acp.ToolKindSwitchMode,
		title: func(map[string]any) string { return "退出计划模式" },
	},
	"AskUserQuestion": {
		kind:  acp.ToolKindOther,
		title: func(map[string]any) string { return "向用户提问" },
	},
	"Agent": {
		kind: acp.ToolKindOther,
		title: func(in map[string]any) string {
			if d := strField(in, "description"); d != "" {
				return "子代理 " + truncate(d, 40)
			}
			return "子代理"
		},
	},
	"SendMessage": {
		kind:  acp.ToolKindOther,
		title: func(map[string]any) string { return "给子代理发消息" },
	},
	"TaskOutput": {
		kind:  acp.ToolKindOther,
		title: func(map[string]any) string { return "查看子代理输出" },
	},
	"TaskStop": {
		kind:  acp.ToolKindOther,
		title: func(map[string]any) string { return "停止子代理" },
	},
	"Skill": {
		kind: acp.ToolKindOther,
		title: func(in map[string]any) string {
			if n := strField(in, "name"); n != "" {
				return "调用技能 " + n
			}
			return "调用技能"
		},
	},
}

// parseInput 把工具入参 JSON 解成 map。非法 JSON 返回 nil（标题退化为工具名）。
func parseInput(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil
	}
	return m
}

// rawOrNil 把入参字符串转成 json.RawMessage；非法 JSON 包成 {"_raw": "..."}，
// 保证客户端拿到的 rawInput 始终是合法 JSON。
func rawOrNil(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	wrapped, err := json.Marshal(map[string]string{"_raw": raw})
	if err != nil {
		return nil
	}
	return wrapped
}
