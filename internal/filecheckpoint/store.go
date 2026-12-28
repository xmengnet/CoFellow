// Package filecheckpoint 保存「写文件前的原样镜像」，为轮次级撤销提供依据。
//
// 设计取舍（与 AGENTS.md 的依赖方向一致）：
//   - 只依赖标准库与内核类型（tools / core/types / config），不碰 UI 与 HTTP；
//   - 记录是 append-only JSONL：崩溃最多丢最后半行，不会写坏已有快照；
//   - 内容按 (会话, 调用 ID, 路径) 哈希落到独立 blob，索引只存元数据，
//     撤销时不需要反推 diff，按字节还原即可。
//
// 「撤销」是反转本轮**所有**快照：同一路径多次写入时取本轮最早那份前像，
// 也就是本轮开始前的磁盘状态。撤销事件本身也落盘，避免用户重复点撤销
// 把撤销后的手工修改再次覆盖。
package filecheckpoint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

const (
	// recordKindUndo 标记一条撤销事件；空 Kind 表示一次写前镜像。
	recordKindUndo = "undo"

	// defaultMaxAge 是快照的保留时长。撤销只对近期轮次有意义，
	// 过期快照交给 Prune 清理，避免应用数据目录无限增长。
	defaultMaxAge = 7 * 24 * time.Hour
)

// Record 是索引里的一行。capture 记录带 Blob；undo 记录用 Calls 标记已撤销的调用。
type Record struct {
	Kind      string    `json:"kind,omitempty"`
	Session   string    `json:"session,omitempty"`
	Turn      string    `json:"turn,omitempty"`
	Call      string    `json:"call,omitempty"`
	Path      string    `json:"path,omitempty"`
	Existed   bool      `json:"existed,omitempty"`
	Mode      uint32    `json:"mode,omitempty"`
	Blob      string    `json:"blob,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	Calls     []string  `json:"calls,omitempty"`
}

// Store 按会话归档写前镜像。
//
// dir 是函数而不是字符串：AppHome 在测试里会切换（config.SetCustomAppHome），
// 构造期钉死路径会把快照写到上一个临时目录。每次操作时再取当前目录。
type Store struct {
	mu       sync.Mutex
	dir      func() string
	prunedAt time.Time
}

// NewStore 构造绑定固定目录的 Store（测试与自定义部署用）。
func NewStore(baseDir string) *Store {
	return &Store{dir: func() string { return baseDir }}
}

// NewLazyStore 构造每次操作时再解析目录的 Store。
func NewLazyStore(dirFn func() string) *Store {
	return &Store{dir: dirFn}
}

var defaultStore = NewLazyStore(func() string {
	return filepath.Join(config.AppHome(), "file-checkpoints")
})

// Default 返回进程内共享的 Store（目录跟随当前 AppHome）。
func Default() *Store { return defaultStore }

// RestoreResult 描述单个文件的还原结果。
type RestoreResult struct {
	Path string
	// Existed 表示还原后文件应当存在（false 表示本轮创建、已删除）。
	Existed bool
	Err     error
}

// CapturePreImage 实现 tools.PreImageSink。
//
// 没有调用 ID 的写入不归档：撤销按调用 ID 归属到某一轮，
// 缺 ID 的记录永远匹配不上，存了只会占空间。
func (s *Store) CapturePreImage(ctx context.Context, img tools.PreImage) {
	if s == nil || img.Path == "" {
		return
	}
	session := tools.SessionFromContext(ctx)
	callID := tools.CallIDFromContext(ctx)
	if session == "" || callID == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()

	dir := s.sessionDir(session)
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o755); err != nil {
		return
	}

	rec := Record{
		Session:   session,
		Turn:      types.TurnIDFromContext(ctx),
		Call:      callID,
		Path:      img.Path,
		Existed:   img.Existed,
		CreatedAt: time.Now(),
	}
	if img.Existed {
		// 内容寻址：同一份前像被多次写入（例如前后两轮状态相同）只存一份。
		rel := filepath.Join("blobs", digestBytes(img.Data)+".bin")
		target := filepath.Join(dir, rel)
		if _, statErr := os.Stat(target); statErr != nil {
			if err := writeFileAtomic(target, img.Data, 0o644); err != nil {
				return
			}
		}
		rec.Blob = rel
		rec.Mode = uint32(img.Mode.Perm())
	}
	s.appendLocked(dir, rec)
}

// PreImageFor 返回某次工具调用写文件前的原样内容。
//
// 供协议适配层生成 diff 内容块（ACP 的 tool_call_update content）：
// 客户端要的是「改前 / 改后」两份全文，自己算差异。
//
// 同一调用写了多个文件时返回第一条记录（一次调用改一个文件是常态）；
// 没有记录返回 ok=false。existed=false 表示该文件是本次新建的，
// 此时 data 为空，调用方应省略 oldText。
func (s *Store) PreImageFor(sessionID, callID string) (path string, data []byte, existed bool, ok bool) {
	if s == nil || sessionID == "" || callID == "" {
		return "", nil, false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.recordsLocked(sessionID)
	if err != nil {
		return "", nil, false, false
	}
	for _, rec := range records {
		if rec.Kind == recordKindUndo || rec.Call != callID {
			continue
		}
		if !rec.Existed {
			return rec.Path, nil, false, true
		}
		blob, err := os.ReadFile(filepath.Join(s.sessionDir(sessionID), rec.Blob))
		if err != nil {
			return rec.Path, nil, false, false
		}
		return rec.Path, blob, true, true
	}
	return "", nil, false, false
}

// Status 报告本轮是否可撤销，以及是否已经撤销过。
//
// available：至少还有一个未撤销的写前镜像；
// undone：有镜像，但全部已撤销（界面据此显示「已撤销」而不是按钮）。
func (s *Store) Status(sessionID string, callIDs []string) (available, undone bool) {
	if s == nil || sessionID == "" || len(callIDs) == 0 {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.recordsLocked(sessionID)
	if err != nil {
		return false, false
	}
	wanted := make(map[string]bool, len(callIDs))
	for _, id := range callIDs {
		if id != "" {
			wanted[id] = true
		}
	}
	undoneCalls := undoneCallsOf(records)
	seen := false
	for _, rec := range records {
		if rec.Kind == recordKindUndo || !wanted[rec.Call] {
			continue
		}
		seen = true
		if !undoneCalls[rec.Call] {
			available = true
		}
	}
	return available, seen && !available
}

// Restore 把 callIDs 对应的文件还原到各自最早一份前像。
//
// 同一路径取记录顺序里的第一份（本轮第一次写入前的状态）；本轮新建的文件会被删除。
// 完成后追加一条 undo 记录，重复撤销不会再次覆盖用户之后的修改。
func (s *Store) Restore(sessionID string, callIDs []string) ([]RestoreResult, error) {
	if s == nil || sessionID == "" || len(callIDs) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.recordsLocked(sessionID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(callIDs))
	for _, id := range callIDs {
		if id != "" {
			wanted[id] = true
		}
	}
	undone := undoneCallsOf(records)

	earliest := make(map[string]Record)
	for _, rec := range records {
		if rec.Kind == recordKindUndo || rec.Path == "" || !wanted[rec.Call] || undone[rec.Call] {
			continue
		}
		if _, ok := earliest[rec.Path]; !ok {
			earliest[rec.Path] = rec
		}
	}
	if len(earliest) == 0 {
		return nil, nil
	}

	paths := make([]string, 0, len(earliest))
	for path := range earliest {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	dir := s.sessionDir(sessionID)
	results := make([]RestoreResult, 0, len(paths))
	restoredCalls := make(map[string]bool)
	for _, path := range paths {
		rec := earliest[path]
		res := RestoreResult{Path: path, Existed: rec.Existed}
		if rec.Existed {
			data, readErr := os.ReadFile(filepath.Join(dir, rec.Blob))
			if readErr != nil {
				res.Err = fmt.Errorf("读取快照失败: %w", readErr)
			} else {
				mode := os.FileMode(rec.Mode)
				if mode == 0 {
					mode = 0o644
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					res.Err = fmt.Errorf("创建目录失败: %w", err)
				} else if err := writeFileAtomic(path, data, mode); err != nil {
					res.Err = fmt.Errorf("还原文件失败: %w", err)
				}
			}
		} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			res.Err = fmt.Errorf("删除文件失败: %w", err)
		}
		if res.Err == nil {
			restoredCalls[rec.Call] = true
		}
		results = append(results, res)
	}

	if len(restoredCalls) > 0 {
		calls := make([]string, 0, len(restoredCalls))
		for id := range restoredCalls {
			calls = append(calls, id)
		}
		sort.Strings(calls)
		s.appendLocked(dir, Record{
			Kind:      recordKindUndo,
			Session:   sessionID,
			CreatedAt: time.Now(),
			Calls:     calls,
		})
	}
	return results, nil
}

// Prune 删除早于 maxAge 的会话快照目录；maxAge <= 0 时用默认保留期。
func (s *Store) Prune(maxAge time.Duration) {
	if s == nil {
		return
	}
	if maxAge <= 0 {
		maxAge = defaultMaxAge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
}

// pruneLocked 每进程最多执行一次，避免每次写入都遍历目录。
func (s *Store) pruneLocked() {
	if !s.prunedAt.IsZero() && time.Since(s.prunedAt) < time.Hour {
		return
	}
	s.prunedAt = time.Now()
	root := s.dir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-defaultMaxAge)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
}

func (s *Store) sessionDir(sessionID string) string {
	return filepath.Join(s.dir(), digest(sessionID))
}

func (s *Store) recordsLocked(sessionID string) ([]Record, error) {
	data, err := os.ReadFile(filepath.Join(s.sessionDir(sessionID), "index.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	records := make([]Record, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec Record
		// 崩溃可能留下半行；跳过而不是让整份索引不可读。
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		records = append(records, rec)
	}
	return records, nil
}

func (s *Store) appendLocked(dir string, rec Record) {
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "index.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(data, '\n'))
}

func undoneCallsOf(records []Record) map[string]bool {
	undone := make(map[string]bool)
	for _, rec := range records {
		if rec.Kind != recordKindUndo {
			continue
		}
		for _, id := range rec.Calls {
			undone[id] = true
		}
	}
	return undone
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:32]
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:32]
}

// writeFileAtomic 写临时文件后重命名，避免中途崩溃留下半份内容。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".checkpoint-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
