package agent

// automation_memory.go：内置「整理项目记忆」模板的原生执行器。
//
// 为什么不用自由 prompt：让模型自己读 db.sqlite、算记忆目录哈希、直接写
// MEMORY.md，会把项目作用域、记忆格式和并发写入全部交给模型即兴发挥。
// 这里把整条链路收进宿主：列项目会话 → MemoryExtractor 提炼 → MemoryStore
// 落盘（自动维护索引）→ 把简短报告写回自动化会话。模型只能看到最终报告，
// 不接触数据库与记忆文件路径。

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/dream"
	"liyp.cc/cofellow/internal/memory/extraction"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
)

const (
	// memoryMaintenanceMaxSessions 是单次记忆整理最多扫描的会话数。
	// 记忆整理是低成本维护任务，不能把全量历史一次灌给模型。
	memoryMaintenanceMaxSessions = 5
	// memoryMaintenanceMaxMessages 是每个会话最多取最近的消息条数。
	memoryMaintenanceMaxMessages = 120
	// memoryMaintenanceWindow 只整理最近这段时间内有更新的会话。
	memoryMaintenanceWindow = 30 * 24 * time.Hour
	// memoryMaintenanceSessionTimeout 是单个会话提炼的模型调用预算。
	memoryMaintenanceSessionTimeout = 90 * time.Second
)

// executeMemoryMaintenance 执行一次项目记忆整理。
//
// 返回值走 Scheduler 的统一结算：成功时 Output 是报告，失败时 Err 带上下文。
// 模型调用失败按可重试处理；配置/记忆关闭等硬错误标 Permanent，避免无意义重试。
func (r *Runtime) executeMemoryMaintenance(
	ctx context.Context,
	a *automation.Automation,
	sess *session.Session,
	workspacePath string,
) automation.RunDispatchResult {
	if a == nil || sess == nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: missing automation or session"), Permanent: true}
	}
	if !r.memoryEnabledValue() {
		return automation.RunDispatchResult{
			Err:       fmt.Errorf("memory maintenance: memory is disabled; enable it in settings first"),
			Permanent: true,
		}
	}
	if r.SessStore == nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: session store is not initialized"), Permanent: true}
	}

	projectRoot := r.projectRootForSession(sess.ID, workspacePath)
	if strings.TrimSpace(projectRoot) == "" {
		projectRoot = workspacePath
	}
	if strings.TrimSpace(projectRoot) == "" {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: project root is empty"), Permanent: true}
	}
	memStore, err := store.NewMemoryStore(config.ProjectMemoryDir(store.ComputeProjectHash(projectRoot)))
	if err != nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: open memory store: %w", err), Permanent: true}
	}

	client := r.ModelClient
	if sel := r.resolveAutomationModel(a.ModelSelection, sess); sel != nil && sel.IsValid() {
		cfg, err := configForSelection(sel)
		if err != nil {
			return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: resolve model: %w", err), Permanent: true}
		}
		client = r.NewModelClient(cfg)
	}
	if client == nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: model client is not initialized"), Permanent: true}
	}
	extractor := extraction.NewMemoryExtractor(memStore, extraction.NewModelExtractor(client))

	metas, err := r.SessStore.ListSessions()
	if err != nil {
		return automation.RunDispatchResult{Err: fmt.Errorf("memory maintenance: list sessions: %w", err)}
	}
	candidates := memoryMaintenanceCandidates(metas, a, sess.ID, projectRoot, workspacePath)
	before, _ := memStore.ListManifest()

	// 进度累积到内存，最终并入报告。
	//
	// 不逐条写会话：自动化会话的既有契约是「首条简短 prompt + 末条报告」，
	// 中间插进度消息会破坏这条契约（既有测试正是这样断言的），也会让任务
	// 时间线变成一串碎片。进度作为报告的一个小节，信息不丢且更易读。
	var progressLog []string
	progress := func(stage, detail string) {
		progressLog = append(progressLog, stage+"："+detail)
	}
	emitMaintenanceProgress(progress, "scan",
		fmt.Sprintf("找到 %d 个候选会话（共 %d 条记忆），开始提炼。", len(candidates), len(before)))

	scannedSessions, scannedMessages, failedSessions := 0, 0, 0
	for _, meta := range candidates {
		source, err := r.SessStore.LoadSession(meta.ID)
		if err != nil || source == nil {
			continue
		}
		history := tailModelMessages(source.Messages, memoryMaintenanceMaxMessages)
		if len(history) < 2 {
			continue
		}
		// 每个会话独立游标 + 独立超时：一个会话的模型调用失败/超时不能
		// 拖垮整次整理，也不能让它的游标污染下一个会话。
		runCtx, cancel := context.WithTimeout(ctx, memoryMaintenanceSessionTimeout)
		fresh := extractor.FreshCursor()
		var extractErr error
		if fresh != nil {
			extractErr = fresh.Extract(runCtx, history)
		} else {
			extractErr = fmt.Errorf("extractor is nil")
		}
		cancel()
		if extractErr != nil {
			failedSessions++
			continue
		}
		scannedSessions++
		scannedMessages += len(history)
		emitMaintenanceProgress(progress, "extract",
			fmt.Sprintf("已处理 %d/%d 个会话（%d 条消息）。", scannedSessions, len(candidates), scannedMessages))
	}

	if failedSessions > 0 {
		emitMaintenanceProgress(progress, "extract",
			fmt.Sprintf("%d 个会话提炼失败/超时，已跳过。", failedSessions))
	}

	after, _ := memStore.ListManifest()
	added, updated := diffMemoryManifest(before, after)

	// 提炼之后必须合并，否则「整理」只是又提炼了一遍 —— 记忆只增不减，
	// 这正是用户看到「整理后记忆反而变多」的原因。
	//
	// 只在索引超限时触发：合并要读全库 + 多次模型调用，记忆没膨胀时没有
	// 做的必要；判据与轮次收尾那条链路保持一致（同一个 ConsolidateIfNeeded）。
	if st, err := memStore.IndexStatus(); err == nil && st.OverLimit {
		emitMaintenanceProgress(progress, "consolidate",
			fmt.Sprintf("索引 %d 行已超限，开始合并（分批，可能耗时几分钟）。", st.Lines))
	}
	outcome := r.consolidateAfterMaintenance(ctx, memStore, client)
	if outcome.Attempted {
		switch {
		case outcome.Err != nil:
			emitMaintenanceProgress(progress, "consolidate", "合并失败："+outcome.Err.Error())
		case outcome.Succeeded:
			emitMaintenanceProgress(progress, "consolidate",
				fmt.Sprintf("合并完成：索引 %d 行 → %d 行。", outcome.BeforeLines, outcome.AfterLines))
		}
	}

	report := buildMemoryMaintenanceReport(a, projectRoot, scannedSessions, scannedMessages, failedSessions, added, updated, outcome)
	if len(progressLog) > 0 {
		report += "\n**执行过程**\n\n"
		for _, line := range progressLog {
			report += "- " + line + "\n"
		}
	}

	// 让自动化会话本身有一条可读的结果。写会话失败不撤销已经完成的记忆
	// 写入，也不触发重试（重试会重复提炼同一批消息）。
	_ = appendAutomationTranscript(r.SessStore, sess, "整理本项目记忆", report)
	r.reportAutomationToAssistant(a, sess, report)

	return automation.RunDispatchResult{SessionID: sess.ID, Output: report}
}

// consolidateAfterMaintenance 在提炼之后收敛记忆库。
//
// 失败不阻断：提炼结果已经落盘，用户能在报告里看到合并失败的原因，
// 下次运行会重试（ConsolidateIfNeeded 自带防抖，不会立刻重来）。
func (r *Runtime) consolidateAfterMaintenance(
	ctx context.Context,
	memStore *store.MemoryStore,
	client loop.ModelClient,
) ConsolidateOutcome {
	outcome := ConsolidateOutcome{}

	status, err := memStore.IndexStatus()
	if err != nil {
		return outcome
	}
	outcome.BeforeLines = status.Lines
	outcome.Attempted = status.OverLimit
	if !status.OverLimit {
		return outcome
	}

	consolidator := dream.NewMemoryConsolidator(memStore, dream.NewModelDreamClient(client))
	// 合并要读全库并多次调用模型，给独立的、更宽松的预算：
	// 整理本来就是后台任务，不该被单会话的 90s 预算卡住。
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	if _, err := consolidator.ConsolidateIfNeeded(runCtx); err != nil {
		outcome.Err = err
		return outcome
	}
	outcome.Succeeded = true
	if after, err := memStore.IndexStatus(); err == nil {
		outcome.AfterLines = after.Lines
	}
	return outcome
}

// memoryMaintenanceCandidates 选出本次要整理的会话。
//
// 只看目标项目、最近 30 天有更新、至少有两条消息的会话；按更新时间倒序取前 N 个。
// 归档会话也包含：它们往往正是「当时的结论还没沉淀」的来源。
func memoryMaintenanceCandidates(
	metas []session.SessionMeta,
	a *automation.Automation,
	ownSessionID, projectRoot, workspacePath string,
) []session.SessionMeta {
	cutoff := time.Now().Add(-memoryMaintenanceWindow)
	out := make([]session.SessionMeta, 0, len(metas))
	for _, m := range metas {
		if m.ID == "" || m.ID == ownSessionID {
			continue
		}
		if m.TaskType == session.SideChatTaskType {
			continue
		}
		// 自动化执行会话自身的 prompt/报告不是用户对话，不该再被提炼。
		if strings.HasPrefix(strings.TrimSpace(m.Title), "自动化 · ") {
			continue
		}
		if m.MessageCount < 2 || m.UpdatedAt.Before(cutoff) {
			continue
		}
		if !memorySessionInProject(m, a, projectRoot, workspacePath) {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if len(out) > memoryMaintenanceMaxSessions {
		out = out[:memoryMaintenanceMaxSessions]
	}
	return out
}

// memorySessionInProject 判断会话是否属于目标项目。
//
// 优先用 ProjectID；旧会话没有 ProjectID 时用 ProjectRoot / WorkspacePath
// 兜底。worktree 会话的 WorkspacePath 是 worktree，ProjectRoot 才是项目根。
func memorySessionInProject(m session.SessionMeta, a *automation.Automation, projectRoot, workspacePath string) bool {
	if a != nil {
		if id := strings.TrimSpace(a.ProjectID); id != "" {
			if strings.TrimSpace(m.ProjectID) == id {
				return true
			}
			// 同一项目的历史会话可能只有 ProjectRoot，没有 ProjectID。
			if strings.TrimSpace(m.ProjectID) != "" {
				return false
			}
		}
	}
	if root := strings.TrimSpace(m.ProjectRoot); root != "" {
		return sameCleanPath(root, projectRoot)
	}
	return sameCleanPath(m.WorkspacePath, workspacePath)
}

func sameCleanPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	if errA != nil {
		absA = a
	}
	absB, errB := filepath.Abs(b)
	if errB != nil {
		absB = b
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}

func tailModelMessages(messages []types.ModelMessage, max int) []types.ModelMessage {
	if max <= 0 || len(messages) <= max {
		return messages
	}
	return messages[len(messages)-max:]
}

// diffMemoryManifest 比较整理前后的索引，给出新增/更新过的文件名。
func diffMemoryManifest(before, after []store.MemoryManifestItem) (added, updated []string) {
	old := make(map[string]string, len(before))
	for _, item := range before {
		old[item.Filename] = item.Description
	}
	for _, item := range after {
		if desc, ok := old[item.Filename]; !ok {
			added = append(added, item.Filename)
		} else if desc != item.Description {
			updated = append(updated, item.Filename)
		}
	}
	sort.Strings(added)
	sort.Strings(updated)
	return added, updated
}

// buildMemoryMaintenanceReport 生成写回会话/运行台账的简短报告。
// maintenanceProgress 是整理过程的进度回调。
//
// 为什么需要：整理要扫多个会话、逐个提炼、再合并，可能跑几分钟。此前它
// 全程静默，报告只在终态追加一次，用户只能看到「结束后的那一条」，中间的
// 失败与进度完全不可见。
type maintenanceProgress func(stage, detail string)

// emitMaintenanceProgress 安全地发出一次进度；emit 为 nil 时静默跳过。
func emitMaintenanceProgress(emit maintenanceProgress, stage, detail string) {
	if emit == nil {
		return
	}
	emit(stage, detail)
}

// ConsolidateOutcome 描述本次整理里「合并」这一步的结果。
//
// 为什么需要它：这个模板叫「整理」，但此前只做提炼（只增），从未合并
// （只减），于是用户看到的就是「越整理越多」。把合并显式建模并写进报告，
// 用户才能判断整理到底有没有收敛。
type ConsolidateOutcome struct {
	Attempted   bool
	Succeeded   bool
	BeforeLines int
	AfterLines  int
	Err         error
}

func buildMemoryMaintenanceReport(
	a *automation.Automation,
	projectRoot string,
	scannedSessions, scannedMessages, failedSessions int,
	added, updated []string,
	outcome ConsolidateOutcome,
) string {
	var b strings.Builder
	b.WriteString("**记忆整理完成。**\n\n")
	if a != nil && strings.TrimSpace(a.ProjectID) != "" {
		b.WriteString("- 项目：" + strings.TrimSpace(a.ProjectID) + "\n")
	}
	b.WriteString("- 项目根：" + projectRoot + "\n")
	b.WriteString(fmt.Sprintf("- 扫描会话：%d 个（%d 条消息）\n", scannedSessions, scannedMessages))
	if len(added) == 0 && len(updated) == 0 {
		b.WriteString("- 记忆变更：无。最近会话没有值得长期保留的新事实，本次没有硬编。\n")
	} else {
		if len(added) > 0 {
			b.WriteString(fmt.Sprintf("- 新增记忆：%d 条\n", len(added)))
			for _, name := range added {
				b.WriteString("  - " + name + "\n")
			}
		}
		if len(updated) > 0 {
			b.WriteString(fmt.Sprintf("- 更新记忆：%d 条\n", len(updated)))
			for _, name := range updated {
				b.WriteString("  - " + name + "\n")
			}
		}
	}
	if outcome.Attempted {
		switch {
		case outcome.Err != nil:
			b.WriteString("- 合并：失败（" + outcome.Err.Error() + "），记忆保持原样，下次运行会重试。\n")
		case outcome.Succeeded:
			b.WriteString(fmt.Sprintf("- 合并：索引 %d 行 → %d 行\n", outcome.BeforeLines, outcome.AfterLines))
			if outcome.AfterLines >= outcome.BeforeLines {
				b.WriteString("  - 未减少：说明现有条目之间没有可安全合并的重复，或模型判断保守。\n")
			}
		default:
			b.WriteString("- 合并：索引未超限，本次跳过。\n")
		}
	}
	if failedSessions > 0 {
		b.WriteString(fmt.Sprintf("- 有 %d 个会话提炼失败/超时，已跳过，下次运行会重试。\n", failedSessions))
	}
	b.WriteString("\n写入均经记忆子系统完成；没有读取应用数据库，也没有直接改写记忆文件。")
	return b.String()
}

// appendAutomationTranscript 给自动化会话追加一问一答，让任务列表里能直接
// 看到这次整理做了什么。失败不返回错误：记忆已经落盘，重试只会重复提炼。
func appendAutomationTranscript(store session.Store, sess *session.Session, prompt, report string) error {
	if store == nil || sess == nil {
		return nil
	}
	now := time.Now()
	if err := appendSessionMessages(sess,
		types.ModelMessage{
			Role:        types.RoleUser,
			Content:     types.NewTextContent(prompt),
			DisplayText: prompt,
			CreatedAt:   now,
		},
		types.ModelMessage{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent(report),
			CreatedAt: now,
		},
	); err != nil {
		return err
	}
	sess.Unread = true
	return store.SaveSession(sess)
}

// appendSessionMessages 同时追加到 transcript 与模型可见投影。
//
// 会话被压缩后 ActiveContext 是模型的唯一输入；只写 Messages 会让宿主机
// 追加的报告「用户看得见、模型看不见」。两处都追加，下一次轮次才有上下文。
func appendSessionMessages(sess *session.Session, messages ...types.ModelMessage) error {
	if sess == nil || len(messages) == 0 {
		return nil
	}
	start := len(sess.Messages)
	sess.Messages = append(sess.Messages, messages...)
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if len(sess.ActiveContext) > 0 {
		sess.ActiveContext = append(sess.ActiveContext, sess.Messages[start:]...)
	}
	return nil
}
