package extraction

// upsert.go：写时消解（ADD / UPDATE / NOOP）。
//
// 为什么需要：只追加不判断的记忆库必然单调膨胀。实测本项目 191 条记忆，
// 其中 project 类 136 条，绝大多数是「某年某月某日做了什么」的逐次开发
// 日志 —— 同一个主题被反复写成新文件，每条都占一行索引。
//
// 这是 Mem0 论文里的核心思路：新事实先与已有记忆比对，再决定是新增、
// 并入旧的、还是什么都不做。我们不做它的向量检索（本地规模用不上），
// 只借「写时判断」这一步 —— 它才是控制膨胀的根本，事后再合并要贵得多。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/memory/store"
)

// extractAction 是模型对单条候选事实给出的动作。
type extractAction string

const (
	actionAdd    extractAction = "add"
	actionUpdate extractAction = "update"
	actionNoop   extractAction = "noop"
)

// updateAction 是把新内容并入某个已有条目的指令。
type updateAction struct {
	// Target 是已有条目的 name 或文件名，由模型在 manifest 里挑选。
	Target string
	Entry  store.MemoryEntry
}

// extractionResult 是一次提炼的结构化结果。
type extractionResult struct {
	Add     []*store.MemoryEntry
	Update  []*updateAction
	SawNoop bool
}

// rawExtractionItem 是模型 JSON 里的单条。
//
// 用宽松结构体解析而不是严格枚举：模型时常漏字段、多给字段，严格解析
// 会让整批结果作废。真正的校验放在转换阶段（缺 target 的 update 降级成
// add，缺 name 的 add 丢弃）。
type rawExtractionItem struct {
	Action      string           `json:"action"`
	Target      string           `json:"target"`
	Name        string           `json:"name"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Type        store.MemoryType `json:"type"`
	Content     string           `json:"content"`
}

// parseExtractionResult 把模型回复解析成动作集合。
//
// 容错策略一律向「不丢事实」倾斜：
//   - action 缺省或未知 → add；
//   - update 缺 target → 降级 add（否则会写出没有归属的条目）；
//   - add 缺 name 或 content → 丢弃（写进去只是空壳，还占索引行）。
func parseExtractionResult(text string) (*extractionResult, error) {
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("extraction: response contained no JSON array")
	}

	var raw []rawExtractionItem
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("extraction: invalid response JSON: %w", err)
	}

	out := &extractionResult{}
	for _, item := range raw {
		action := extractAction(strings.ToLower(strings.TrimSpace(item.Action)))
		entry := store.MemoryEntry{
			Name:        strings.TrimSpace(item.Name),
			Title:       strings.TrimSpace(item.Title),
			Description: strings.TrimSpace(item.Description),
			Type:        item.Type,
			Content:     strings.TrimSpace(item.Content),
		}

		switch action {
		case actionNoop:
			out.SawNoop = true
			continue
		case actionUpdate:
			target := strings.TrimSpace(item.Target)
			if target == "" {
				// 没有 target 的 update 无处可并，降级成新增。
				action = actionAdd
			} else if entry.Content == "" && entry.Description == "" {
				// 空 update 等于 noop。
				continue
			} else {
				out.Update = append(out.Update, &updateAction{Target: target, Entry: entry})
				continue
			}
		case actionAdd:
			// 落下去走下面的 add 分支
		default:
			// 未知动作按新增处理：宁可多存一条，也不能静默丢事实。
			action = actionAdd
		}

		if entry.Name == "" || entry.Content == "" {
			continue
		}
		if entry.Type == "" {
			entry.Type = store.TypeFeedback
		}
		out.Add = append(out.Add, &entry)
	}
	return out, nil
}

// ApplyStats 是一次写入的结果计数，供日志与测试断言。
type ApplyStats struct {
	Created int
	Updated int
	// Skipped 包含写入失败与被质量闸门拦下的条目。
	Skipped int
	// Filtered 是被耐久性闸门拦下的条目数（已含在 Skipped 里）。
	//
	// 单独计数是为了能回答「闸门到底拦了多少」——只报 Skipped 会把它和
	// 磁盘写入失败混在一起，看不出闸门有没有在起作用。
	Filtered int
}

// memoryApplier 把动作集合落到记忆库。
type memoryApplier struct {
	store *store.MemoryStore
}

func newApplier(st *store.MemoryStore) *memoryApplier {
	return &memoryApplier{store: st}
}

// Apply 执行全部动作。返回统计信息。
//
// 单条失败不中断整批：一条写坏（磁盘、权限、名字非法）不该让同批其余
// 事实一起丢掉。失败计入 Skipped。
func (a *memoryApplier) Apply(ctx context.Context, res *extractionResult) (ApplyStats, error) {
	var stats ApplyStats
	if a == nil || a.store == nil || res == nil {
		return stats, nil
	}

	for _, entry := range res.Add {
		if entry == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		// 耐久性闸门：形态上明显是「逐次开发日志」的 project 条目直接丢弃。
		// 放在写入前而不是事后清理：写进去再删会留下索引抖动，且下次整理
		// 又要多花一次模型调用去判定。
		if shouldSkipEntry(entry) {
			stats.Filtered++
			stats.Skipped++
			continue
		}
		if err := a.store.SaveMemory(entry); err != nil {
			stats.Skipped++
			continue
		}
		stats.Created++
	}

	for _, upd := range res.Update {
		if upd == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		created, ok, err := a.applyUpdate(upd)
		if err != nil || !ok {
			stats.Skipped++
			continue
		}
		if created {
			// 目标已不存在，实际落成了一条新记忆：计数按新增算，
			// 否则日志会显示「更新了 1 条」而库里凭空多了个文件。
			stats.Created++
			continue
		}
		stats.Updated++
	}

	return stats, nil
}

// applyUpdate 把新内容并入已有条目；目标不存在时降级为新建。
//
// 保住原文件名是关键：索引行按文件名定位，换了名字就会同时多出「删不掉的
// 旧行」和「新增的一行」，等于没合并。
func (a *memoryApplier) applyUpdate(upd *updateAction) (created bool, ok bool, err error) {
	filename := normalizeTarget(upd.Target)
	if filename == "" {
		return false, false, nil
	}

	existing, loadErr := a.store.LoadMemory(filename)
	if loadErr != nil {
		// 目标不在了（被整理删掉/改名）：当作新事实写入，而不是丢弃。
		entry := upd.Entry
		if entry.Name == "" {
			entry.Name = strings.TrimSuffix(filename, ".md")
		}
		if saveErr := a.store.SaveMemory(&entry); saveErr != nil {
			return false, false, nil
		}
		return true, true, nil
	}

	// 保留既有 meta 中模型没给的部分：update 常常只带增量正文。
	merged := *existing
	if v := strings.TrimSpace(upd.Entry.Title); v != "" {
		merged.Title = v
	}
	if v := strings.TrimSpace(upd.Entry.Description); v != "" {
		merged.Description = v
	}
	if upd.Entry.Type != "" {
		merged.Type = upd.Entry.Type
	}
	// 正文由模型负责给出合并后的完整版本：它看得到旧正文（提示词里带了），
	// 我们不再自作主张拼接 —— 机械拼接会让文件越更新越长。
	if v := strings.TrimSpace(upd.Entry.Content); v != "" {
		merged.Content = v
	}

	if err := a.store.SaveMemory(&merged); err != nil {
		return false, false, err
	}
	return false, true, nil
}

// normalizeTarget 把模型给的目标收敛成文件名。
func normalizeTarget(target string) string {
	t := strings.TrimSpace(target)
	if t == "" {
		return ""
	}
	// 只接受裸文件名或 slug：带路径分隔符的输入一律拒绝，避免越出记忆目录。
	if strings.ContainsAny(t, `/\`) || strings.Contains(t, "..") {
		return ""
	}
	if !strings.HasSuffix(t, ".md") {
		t += ".md"
	}
	return t
}
