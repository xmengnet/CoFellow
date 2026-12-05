package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// 本文件覆盖「按需加载工具面」的执行循环行为：裁剪、公告、提升与未提升调用拒绝。
//
// 用脚本化的假客户端驱动多步轮次：第 n 次 Chat 返回预置的响应（文本或工具调用），
// 断言「发给模型的工具面」与「回灌给模型的历史」两条事实。

// scriptedClient 按调用序号返回预置响应，并记录每次请求看到的工具面与历史。
type scriptedClient struct {
	steps []*ModelStepResponse
	seen  []types.ModelMessage
	hist  [][]types.ModelMessage
	defs  [][]tools.ToolMetadata
	calls []types.ModelToolCall
}

func (c *scriptedClient) Chat(_ context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.seen = append([]types.ModelMessage(nil), messages...)
	c.hist = append(c.hist, c.seen)
	names := make([]tools.ToolMetadata, len(toolDefs))
	copy(names, toolDefs)
	c.defs = append(c.defs, names)
	index := len(c.defs) - 1
	if index >= len(c.steps) {
		return &ModelStepResponse{Text: "done"}, nil
	}
	for _, call := range c.steps[index].ToolCalls {
		c.calls = append(c.calls, call)
	}
	return c.steps[index], nil
}

func (c *scriptedClient) defNames(step int) []string {
	if step >= len(c.defs) {
		return nil
	}
	out := make([]string, 0, len(c.defs[step]))
	for _, def := range c.defs[step] {
		out = append(out, def.Name)
	}
	return out
}

func hasName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// toolSurfaceRegistry 构造「常驻 + 按需」两类工具并存的最小注册表。
func toolSurfaceRegistry(t *testing.T) *tools.Registry {
	t.Helper()
	reg := tools.NewRegistry()
	if err := reg.Register(stubFixedTool{name: "read"}); err != nil {
		t.Fatalf("register read: %v", err)
	}
	searchTool := &builtin.ToolSearchTool{Registry: reg}
	if err := reg.Register(searchTool); err != nil {
		t.Fatalf("register ToolSearch: %v", err)
	}
	for _, name := range []string{"pdf__open_document", "pdf__read_document"} {
		meta := tools.ToolMetadata{
			Name:        name,
			Description: "PDF tool " + name,
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			Deferrable:  true,
		}
		if err := reg.Register(stubFixedTool{name: name, meta: meta}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	return reg
}

// stubFixedTool 是带可选元数据的固定行为工具。
type stubFixedTool struct {
	name    string
	meta    tools.ToolMetadata
	output  string
	execute error
}

func (s stubFixedTool) Metadata() tools.ToolMetadata {
	if s.meta.Name != "" {
		return s.meta
	}
	return tools.ToolMetadata{Name: s.name, ReadOnly: true}
}

func (s stubFixedTool) Execute(context.Context, json.RawMessage) (string, error) {
	if s.execute != nil {
		return "", s.execute
	}
	return s.output, nil
}

// TestToolLoadingDeferHidesDeferrableTools 按需模式下，请求里只有常驻工具 + ToolSearch。
func TestToolLoadingDeferHidesDeferrableTools(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	client := &scriptedClient{steps: []*ModelStepResponse{{Text: "done"}}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	if _, err := tl.ExecuteTurn(context.TODO(), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	names := client.defNames(0)
	if !hasName(names, "read") {
		t.Fatalf("resident tool must be present: %v", names)
	}
	if !hasName(names, toolSearchToolName) {
		t.Fatalf("ToolSearch must be present when something is deferred: %v", names)
	}
	for _, name := range []string{"pdf__open_document", "pdf__read_document"} {
		if hasName(names, name) {
			t.Fatalf("deferred tool %q must not be in the first request: %v", name, names)
		}
	}
}

// TestToolLoadingFullKeepsEverything 全量模式保持旧行为：所有注册工具都在请求里。
func TestToolLoadingFullKeepsEverything(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	client := &scriptedClient{steps: []*ModelStepResponse{{Text: "done"}}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingFull})

	if _, err := tl.ExecuteTurn(context.TODO(), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	names := client.defNames(0)
	for _, want := range []string{"read", toolSearchToolName, "pdf__open_document", "pdf__read_document"} {
		if !hasName(names, want) {
			t.Fatalf("full mode must expose %q: %v", want, names)
		}
	}
}

// TestToolLoadingAnnouncesDeferredNamesOnlyOnce 公告只列名字，且会话内只插一次。
func TestToolLoadingAnnouncesDeferredNamesOnlyOnce(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	client := &scriptedClient{steps: []*ModelStepResponse{{Text: "first"}, {Text: "second"}}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	firstHistory, err := tl.ExecuteTurn(context.TODO(), "one", nil)
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	// 第二轮把上一轮返回的 history 带回来：真实会话就是这么推进的，
	// 上一轮的公告因此留在上下文里，第二轮不应再插一条重复公告。
	if _, err := tl.ExecuteTurn(context.TODO(), "two", firstHistory); err != nil {
		t.Fatalf("second turn: %v", err)
	}

	// 第一轮请求里必须有公告，并且只列名字（不含 schema）。
	first := joinHistoryText(client.hist[0])
	if !strings.Contains(first, "按需加载") {
		t.Fatalf("first request must announce deferred tools: %s", first)
	}
	if strings.Contains(first, `"parameters"`) {
		t.Fatalf("announcement must not leak schemas: %s", first)
	}

	// 第二轮请求（同一份历史延续）里公告总量仍应为 1：
	// announcedDeferred 记录了已公告的工具，不会重播。
	second := joinHistoryText(client.hist[len(client.hist)-1])
	occurrences := strings.Count(second, "以下工具可按需加载")
	if occurrences != 1 {
		t.Fatalf("announcement must appear exactly once across the conversation, got %d: %s", occurrences, second)
	}
}

// joinHistoryText 把一次请求的历史拼成文本，便于断言提醒文本。
func joinHistoryText(messages []types.ModelMessage) string {
	var sb strings.Builder
	for _, msg := range messages {
		sb.WriteString(msg.Content.Text)
		sb.WriteString("\n")
	}
	return sb.String()
}

// TestToolLoadingRejectsUnpromotedCall 未提升的工具调用被拒绝，且 ToolResult 保持闭合。
func TestToolLoadingRejectsUnpromotedCall(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	call := types.ModelToolCall{
		ID:    "call_1",
		Name:  "pdf__read_document",
		Input: json.RawMessage(`{}`),
	}
	client := &scriptedClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{call}},
		{Text: "done"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	history, err := tl.ExecuteTurn(context.TODO(), "hi", nil)
	if err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	var found bool
	var message string
	for _, msg := range history {
		if msg.Role != types.RoleTool || msg.ToolCallID != "call_1" {
			continue
		}
		found = true
		message = msg.Content.Text
	}
	if !found {
		t.Fatal("ToolResult must be present for every ToolCall (invariant 2)")
	}
	if !strings.Contains(message, "ToolSearch") {
		t.Fatalf("rejection must instruct the model to search first, got %q", message)
	}
	// 下一步请求里仍然看不到该工具的 schema（它没有被提升）。
	if hasName(client.defNames(1), "pdf__read_document") {
		t.Fatalf("unpromoted tool must not enter the surface: %v", client.defNames(1))
	}
}

// TestToolLoadingPromotesAfterSearch ToolSearch 命中后，下一步请求直接带上该工具。
func TestToolLoadingPromotesAfterSearch(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	searchCall := types.ModelToolCall{
		ID:    "call_search",
		Name:  toolSearchToolName,
		Input: json.RawMessage(`{"query":"select:pdf__read_document"}`),
	}
	useCall := types.ModelToolCall{
		ID:    "call_use",
		Name:  "pdf__read_document",
		Input: json.RawMessage(`{}`),
	}
	client := &scriptedClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{searchCall}},
		{ToolCalls: []types.ModelToolCall{useCall}},
		{Text: "done"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	history, err := tl.ExecuteTurn(context.TODO(), "hi", nil)
	if err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	if !hasName(client.defNames(1), "pdf__read_document") {
		t.Fatalf("promoted tool must be in the next request: %v", client.defNames(1))
	}

	// 提升后的调用必须真的执行成功，而不是被拒绝。
	var toolResult string
	for _, msg := range history {
		if msg.Role == types.RoleTool && msg.ToolCallID == "call_use" {
			toolResult = msg.Content.Text
		}
	}
	if strings.Contains(toolResult, "按需加载状态") {
		t.Fatalf("promoted call must not be rejected, got %q", toolResult)
	}
}

// TestToolLoadingPromotionIsSessionScoped 提升在会话（TurnLoop 实例）内持久：
// 第二轮不需要重新搜索。
func TestToolLoadingPromotionIsSessionScoped(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	searchCall := types.ModelToolCall{
		ID:    "call_search",
		Name:  toolSearchToolName,
		Input: json.RawMessage(`{"query":"select:pdf__read_document"}`),
	}
	client := &scriptedClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{searchCall}},
		{Text: "first done"},
		{Text: "second done"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	if _, err := tl.ExecuteTurn(context.TODO(), "one", nil); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if _, err := tl.ExecuteTurn(context.TODO(), "two", nil); err != nil {
		t.Fatalf("second turn: %v", err)
	}

	// 第三份请求（第二轮的第一步）仍应包含已提升的工具。
	if !hasName(client.defNames(2), "pdf__read_document") {
		t.Fatalf("promotion must persist across turns in the same loop: %v", client.defNames(2))
	}
}

// TestToolLoadingPrunesRetiredTools 插件下线后提升记录被清理：
// 重新启用时不应被当成「已提升」而漏发 schema。
func TestToolLoadingPrunesRetiredTools(t *testing.T) {
	metas := []tools.ToolMetadata{
		{Name: "read"},
		{Name: "pdf__read_document", Deferrable: true},
	}
	promoted := map[string]bool{"pdf__read_document": true}
	announced := map[string]bool{"pdf__read_document": true}

	pruneRetiredTools(metas, promoted, announced)
	if !promoted["pdf__read_document"] {
		t.Fatal("still-registered tool must stay promoted")
	}

	// 工具被移除（插件停用）后记录必须清空。
	pruneRetiredTools([]tools.ToolMetadata{{Name: "read"}}, promoted, announced)
	if promoted["pdf__read_document"] || announced["pdf__read_document"] {
		t.Fatal("retired tool records must be pruned")
	}
}

// TestSelectTurnToolDefsFullModeKeepsSurface 全量模式不改动工具面。
func TestSelectTurnToolDefsFullModeKeepsSurface(t *testing.T) {
	metas := []tools.ToolMetadata{
		{Name: "read"},
		{Name: "pdf__read_document", Deferrable: true},
		{Name: toolSearchToolName},
	}
	selection := selectTurnToolDefs(metas, ToolLoadingFull, map[string]bool{})
	if len(selection.defs) != 3 || len(selection.deferred) != 0 {
		t.Fatalf("full mode must pass through: %+v", selection)
	}
}

// TestSelectTurnToolDefsOmitsSearchWhenNothingDeferred 没有可延迟的工具时不加 ToolSearch。
func TestSelectTurnToolDefsOmitsSearchWhenNothingDeferred(t *testing.T) {
	metas := []tools.ToolMetadata{
		{Name: "read"},
		{Name: toolSearchToolName},
	}
	selection := selectTurnToolDefs(metas, ToolLoadingDefer, map[string]bool{})
	if len(selection.deferred) != 0 {
		t.Fatalf("no deferrable tools expected: %v", selection.deferred)
	}
	if hasName(namesOf(selection.defs), toolSearchToolName) {
		t.Fatalf("ToolSearch must not be added when nothing is deferred: %v", namesOf(selection.defs))
	}
}

func namesOf(metas []tools.ToolMetadata) []string {
	out := make([]string, 0, len(metas))
	for _, meta := range metas {
		out = append(out, meta.Name)
	}
	return out
}

// TestDeferredAnnouncementSkipsPromotedAndAnnounced 公告只覆盖「新出现的未提升工具」。
func TestDeferredAnnouncementSkipsPromotedAndAnnounced(t *testing.T) {
	deferred := []string{"a", "b", "c"}
	promoted := map[string]bool{"a": true}
	announced := map[string]bool{"b": true}

	text, fresh := deferredAnnouncement(deferred, promoted, announced)
	if text == "" {
		t.Fatal("expected an announcement for the fresh tool")
	}
	if len(fresh) != 1 || fresh[0] != "c" {
		t.Fatalf("only c should be announced, got %v", fresh)
	}
	if strings.Contains(text, "\na\n") || strings.Contains(text, "\nb\n") {
		t.Fatalf("announcement must not list promoted/announced tools: %s", text)
	}
}

// lockToolsTool 是返回 ErrLockTurnTools 的工具，用于验证「锁定工具面」的边界。
type lockToolsTool struct {
	name string
}

func (l lockToolsTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: l.name, ReadOnly: true}
}

func (l lockToolsTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "", tools.ErrLockTurnTools
}

// TestToolLoadingLockCoversWholeRegistry ErrLockTurnTools 必须锁住**注册表全量**，
// 而不是本轮 toolDefs。按需加载下后者只是可见子集，用它会留下大量仍可执行
// 但不再声明的工具（模型照样能调，产品边界失效）。
func TestToolLoadingLockCoversWholeRegistry(t *testing.T) {
	reg := toolSurfaceRegistry(t)
	// 一个会触发锁定的常驻工具。
	if err := reg.Register(lockToolsTool{name: "locknow"}); err != nil {
		t.Fatalf("register locknow: %v", err)
	}

	lockCall := types.ModelToolCall{ID: "call_lock", Name: "locknow", Input: json.RawMessage(`{}`)}
	// 锁定之后模型仍尝试调用被延迟的工具：锁定生效时这次调用必须是「未注册」。
	deferredCall := types.ModelToolCall{ID: "call_pdf", Name: "pdf__read_document", Input: json.RawMessage(`{}`)}
	client := &scriptedClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{lockCall}},
		{ToolCalls: []types.ModelToolCall{deferredCall}},
		{Text: "done"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{ToolLoading: ToolLoadingDefer})

	history, err := tl.ExecuteTurn(context.TODO(), "hi", nil)
	if err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	// 锁定后请求里不应再有工具定义。
	if defs := client.defNames(1); len(defs) != 0 {
		t.Fatalf("tool surface must be locked after ErrLockTurnTools, got %v", defs)
	}

	var rejected string
	for _, msg := range history {
		if msg.Role == types.RoleTool && msg.ToolCallID == "call_pdf" {
			rejected = msg.Content.Text
		}
	}
	if rejected == "" {
		t.Fatal("ToolResult must be present after lock (invariant 2)")
	}
	// 锁死后任何工具调用都必须被拒（含已提升/延迟工具），且不能给「先搜索」的指引——
	// 那条指引会让模型绕过产品边界。
	if !strings.Contains(rejected, "锁定") {
		t.Fatalf("locked surface must reject all calls with an explicit reason, got %q", rejected)
	}
	if strings.Contains(rejected, "ToolSearch") {
		t.Fatalf("locked surface must not suggest searching: %q", rejected)
	}
}
