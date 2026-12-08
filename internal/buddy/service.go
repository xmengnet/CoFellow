package buddy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/agent"
	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	memstore "liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

// Service 是伙伴领域服务：Profile / Home / canonical 绑定 / 生命周期 / runner 覆盖层。
//
// 它不实现轮次编排：发消息、停止、快照全部调用 internal/agent/service。
type Service struct {
	store        *Store
	sessions     session.Store
	agent        *agentservice.Service
	projects     project.Store
	globalSkills func() *skills.Registry
	// locks 是每个伙伴一把的写锁（生命周期与 EnsureCanonical 串行化）。
	locks sync.Map // buddyID -> *sync.Mutex
	// defaultMu 串行化默认伙伴播种，避免 app 与 remote 同时启动时建出两个。
	defaultMu sync.Mutex
}

// Config 是服务依赖。
type Config struct {
	Store    *Store
	Sessions session.Store
	Agent    *agentservice.Service
	Projects project.Store
	// GlobalSkills 返回运行时当前的全局技能注册表；伙伴在它的基础上叠加自己的
	// 用户/插件/内置技能。可为 nil（测试或最小宿主）。
	GlobalSkills func() *skills.Registry
}

// NewService 构造伙伴服务。
func NewService(cfg Config) (*Service, error) {
	if cfg.Store == nil {
		return nil, fmt.Errorf("buddy: store is required")
	}
	if cfg.Sessions == nil {
		return nil, fmt.Errorf("buddy: session store is required")
	}
	if cfg.Agent == nil {
		return nil, fmt.Errorf("buddy: agent service is required")
	}
	return &Service{
		store:        cfg.Store,
		sessions:     cfg.Sessions,
		agent:        cfg.Agent,
		projects:     cfg.Projects,
		globalSkills: cfg.GlobalSkills,
	}, nil
}

// Close 关闭底层存储。
func (s *Service) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Close()
}

func (s *Service) lock(buddyID string) *sync.Mutex {
	if v, ok := s.locks.Load(buddyID); ok {
		return v.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := s.locks.LoadOrStore(buddyID, mu)
	return actual.(*sync.Mutex)
}

func newBuddyID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("buddy_%d", time.Now().UnixNano())
	}
	return "buddy_" + hex.EncodeToString(raw[:])
}

// CreateInput 是创建伙伴的入参。
type CreateInput struct {
	DisplayName string `json:"name"`
	Description string `json:"description,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	// AvatarImagePath / AvatarCrop 用于手机端上传自定义头像：手机把原图
	// 传到附件目录后只回传路径与裁剪框，由桌面裁剪成 256×256 的 data URL，
	// 避免把几 MB 的原图塞进 JSON 与 Profile 行。
	AvatarImagePath string      `json:"avatarImagePath,omitempty"`
	AvatarCrop      *AvatarCrop `json:"avatarCrop,omitempty"`
	// ProviderID / ModelID / ReasoningLevel 是这位伙伴主会话的模型选择；
	// 为空表示跟随全局默认（与 Cindy 创建页的「跟随伙伴默认模型」一致）。
	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
}

// resolveAvatar 把创建入参折成 Profile.Avatar。
//
// AvatarImagePath 只接受附件目录里的文件：这个字段来自 HTTP 请求，如果不加
// 限制，手机端就能让桌面读取任意路径并把内容编码回头像。
func (s *Service) resolveAvatar(in CreateInput) (string, error) {
	path := strings.TrimSpace(in.AvatarImagePath)
	if path == "" {
		return NormalizeAvatar(in.Avatar), nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("buddy: resolve avatar image: %w", err)
	}
	attachments, err := filepath.Abs(filepath.Join(config.AppHome(), "attachments"))
	if err != nil {
		return "", fmt.Errorf("buddy: resolve attachments dir: %w", err)
	}
	if abs != attachments && !strings.HasPrefix(abs, attachments+string(filepath.Separator)) {
		return "", fmt.Errorf("buddy: avatar image must be an uploaded attachment")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("buddy: read avatar image: %w", err)
	}
	if info.IsDir() || info.Size() > maxAvatarSourceBytes {
		return "", fmt.Errorf("buddy: avatar image is too large")
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("buddy: read avatar image: %w", err)
	}
	return RenderAvatarDataURL(raw, in.AvatarCrop)
}

// Create 创建伙伴：Home + 项目 + canonical 会话 + 关联。
func (s *Service) Create(ctx context.Context, in CreateInput) (*Profile, error) {
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		return nil, fmt.Errorf("buddy: name is required")
	}
	if len([]rune(name)) > 64 {
		return nil, fmt.Errorf("buddy: name is too long (max 64)")
	}
	avatar, err := s.resolveAvatar(in)
	if err != nil {
		return nil, err
	}
	id := newBuddyID()
	home := OpenHome(id)
	if err := home.Ensure(name); err != nil {
		return nil, err
	}

	profile := &Profile{
		ID:          id,
		DisplayName: name,
		Description: strings.TrimSpace(in.Description),
		Avatar:      avatar,
		Status:      StatusActive,
		Version:     1,
	}

	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()

	if err := s.store.CreateProfile(ctx, profile); err != nil {
		return nil, err
	}

	projectID, _ := s.ensureProject(ctx, id, name, home.Workspace)
	sess, err := s.createCanonicalSession(ctx, profile, home, projectID, in)
	if err != nil {
		_ = s.store.DeleteProfile(ctx, id)
		return nil, err
	}
	if err := s.store.LinkSession(ctx, &Link{
		BuddyID:        id,
		SessionID:      sess.ID,
		Role:           RoleCanonical,
		ProfileVersion: profile.Version,
	}); err != nil {
		_ = s.store.DeleteProfile(ctx, id)
		return nil, err
	}
	profile.CanonicalSessionID = sess.ID
	if err := s.store.SetCanonicalMirror(ctx, id, sess.ID); err != nil {
		return nil, err
	}
	return profile, nil
}

// ensureProject 把伙伴 workspace 注册成普通项目；已存在同路径项目则复用。
func (s *Service) ensureProject(ctx context.Context, buddyID, name, workspace string) (string, error) {
	if s.projects == nil {
		return "", nil
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		abs = workspace
	}
	if list, err := s.projects.ListProjects(); err == nil {
		for _, p := range list {
			if p == nil {
				continue
			}
			if path, err := filepath.Abs(p.Path); err == nil && path == abs {
				return p.ID, nil
			}
		}
	}
	item := &project.ProjectItem{
		ID:        "proj_" + buddyID,
		Name:      name,
		Path:      abs,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := s.projects.CreateProject(item); err != nil {
		return "", err
	}
	return item.ID, nil
}

// createCanonicalSession 新建伙伴的主会话（普通会话，标题 = 伙伴名）。
func (s *Service) createCanonicalSession(ctx context.Context, p *Profile, home *Home, projectID string, in CreateInput) (*session.Session, error) {
	sess, err := s.agent.CreateSession(ctx, agentservice.CreateSessionRequest{
		WorkspacePath: home.Workspace,
		Title:         p.DisplayName,
		ProjectID:     projectID,
		Channel:       "buddy",
	})
	if err != nil {
		return nil, err
	}
	// 项目根 = 伙伴 workspace：记忆库、项目技能与项目设置都按它隔离。
	sess.ProjectRoot = home.Workspace
	// 创建页可指定模型；留空则跟随全局（会话字段为空时 runner 用全局模型）。
	if providerID := strings.TrimSpace(in.ProviderID); providerID != "" {
		sess.ProviderID = providerID
		sess.ModelID = strings.TrimSpace(in.ModelID)
		sess.ReasoningLevel = strings.TrimSpace(in.ReasoningLevel)
	}
	if err := s.sessions.SaveSession(sess); err != nil {
		return nil, fmt.Errorf("buddy: save canonical session: %w", err)
	}
	return sess, nil
}

// 默认伙伴（对齐 Cindy 的 cindy-default）：首次列出伙伴时若一个都没有，就
// 自动建一个；用户删掉后不再复活（buddy_meta.default_seeded 是墓碑）。
const (
	DefaultBuddyName        = "小满"
	DefaultBuddyDescription = "你的长期 AI 伙伴"
	// metaDefaultSeeded 记录默认伙伴已经播过种；删除伙伴不删这条。
	metaDefaultSeeded = "default_seeded"
)

// EnsureDefault 确保当前用户有一个默认伙伴。幂等：
//   - 已有任何伙伴：标记已播种，不新建（老用户升级时不额外塞一个）；
//   - 已播种过（默认伙伴被删了）：不新建；
//   - 否则创建 DefaultBuddyName 并标记。
//
// 返回新建的伙伴；没有新建时返回 nil, nil。
func (s *Service) EnsureDefault(ctx context.Context) (*Profile, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	s.defaultMu.Lock()
	defer s.defaultMu.Unlock()

	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	if len(profiles) > 0 {
		// 老用户已经自己建过伙伴：把墓碑补上，避免以后全删光又冒出一个默认伙伴。
		if _, ok, _ := s.store.Meta(ctx, metaDefaultSeeded); !ok {
			_ = s.store.SetMeta(ctx, metaDefaultSeeded, "1")
		}
		return nil, nil
	}
	if _, ok, err := s.store.Meta(ctx, metaDefaultSeeded); err != nil {
		return nil, err
	} else if ok {
		return nil, nil
	}

	profile, err := s.Create(ctx, CreateInput{
		DisplayName: DefaultBuddyName,
		Description: DefaultBuddyDescription,
		Avatar:      DefaultAvatar,
	})
	if err != nil {
		return nil, err
	}
	// 先建后写墓碑：Create 失败时下次还能重试。
	if err := s.store.SetMeta(ctx, metaDefaultSeeded, "1"); err != nil {
		return profile, err
	}
	return profile, nil
}

// List 返回全部伙伴（canonical 镜像从 links 派生，保证一致）。
func (s *Service) List(ctx context.Context) ([]*Profile, error) {
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if link, err := s.store.CanonicalLink(ctx, p.ID); err == nil {
			p.CanonicalSessionID = link.SessionID
		}
	}
	return profiles, nil
}

// Get 读取一个伙伴（canonical 镜像以 links 为准）。
func (s *Service) Get(ctx context.Context, buddyID string) (*Profile, error) {
	p, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return nil, err
	}
	if link, err := s.store.CanonicalLink(ctx, buddyID); err == nil {
		p.CanonicalSessionID = link.SessionID
	}
	return p, nil
}

// IsCanonicalSession 报告某个会话当前是否是某个伙伴的主会话。
//
// 供 Runtime 的 CronCreate 判定「助手控制面」：助手会话里创建定时任务
// 必须显式选择项目或 assistant scope，不能默认把后台轮次写回对话。
func (s *Service) IsCanonicalSession(sessionID string) bool {
	if s == nil || s.store == nil {
		return false
	}
	ok, err := s.store.IsCanonicalSession(context.Background(), sessionID)
	return err == nil && ok
}

// TaskOwners 返回 delegation 任务 → 伙伴显示名，供侧栏画来源标记。
func (s *Service) TaskOwners(ctx context.Context) (map[string]string, error) {
	return s.store.TaskOwners(ctx)
}

// EnsureCanonical 返回伙伴的主会话；缺失或已归档时在锁内重建。
func (s *Service) EnsureCanonical(ctx context.Context, buddyID string) (*session.Session, error) {
	mu := s.lock(buddyID)
	mu.Lock()
	defer mu.Unlock()
	return s.ensureCanonicalLocked(ctx, buddyID)
}

func (s *Service) ensureCanonicalLocked(ctx context.Context, buddyID string) (*session.Session, error) {
	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return nil, err
	}
	home := OpenHome(buddyID)

	link, linkErr := s.store.CanonicalLink(ctx, buddyID)
	// 重建 canonical 时沿用旧会话的模型选择（用户可能给伙伴单独选过模型）。
	modelIn := CreateInput{}
	if linkErr == nil {
		if old, loadErr := s.sessions.LoadSession(link.SessionID); loadErr == nil && old != nil {
			if !old.Archived {
				return old, nil
			}
			modelIn.ProviderID = old.ProviderID
			modelIn.ModelID = old.ModelID
			modelIn.ReasoningLevel = old.ReasoningLevel
		}
		// 会话丢了或已归档：结束旧关联，重建。
		_ = s.store.ArchiveLink(ctx, link.SessionID)
	} else if !errors.Is(linkErr, ErrNotFound) {
		return nil, linkErr
	}

	projectID, _ := s.ensureProject(ctx, profile.ID, profile.DisplayName, home.Workspace)
	sess, err := s.createCanonicalSession(ctx, profile, home, projectID, modelIn)
	if err != nil {
		return nil, err
	}
	if err := s.store.LinkSession(ctx, &Link{
		BuddyID:        buddyID,
		SessionID:      sess.ID,
		Role:           RoleCanonical,
		ProfileVersion: profile.Version,
	}); err != nil {
		return nil, err
	}
	_ = s.store.SetCanonicalMirror(ctx, buddyID, sess.ID)
	return sess, nil
}

// SendResult 是一次「给伙伴发消息」的回执。
type SendResult struct {
	BuddyID   string `json:"buddyId"`
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId,omitempty"`
	Queued    bool   `json:"queued"`
}

// Send 把一条用户消息发给伙伴的主会话（忙时排队）。
func (s *Service) Send(ctx context.Context, buddyID, text string) (SendResult, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return SendResult{}, fmt.Errorf("buddy: message is empty")
	}
	sess, err := s.EnsureCanonical(ctx, buddyID)
	if err != nil {
		return SendResult{}, err
	}
	res, err := s.agent.Submit(ctx, agentservice.Submission{
		SessionID:   sess.ID,
		Content:     types.NewTextContent(text),
		DisplayText: text,
		Channel:     "buddy",
	})
	if err != nil {
		return SendResult{}, err
	}
	return SendResult{BuddyID: buddyID, SessionID: sess.ID, TurnID: res.TurnID, Queued: res.Queued}, nil
}

// Interrupt 停止伙伴当前轮。
func (s *Service) Interrupt(ctx context.Context, buddyID string) error {
	link, err := s.store.CanonicalLink(ctx, buddyID)
	if err != nil {
		return err
	}
	return s.agent.InterruptWithReason(link.SessionID, agentsession.InterruptReasonBuddyStop)
}

// Pause 暂停伙伴：置状态并停掉它所有会话的当前轮，历史与 Home 全保留。
func (s *Service) Pause(ctx context.Context, buddyID string) error {
	mu := s.lock(buddyID)
	mu.Lock()
	defer mu.Unlock()

	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return err
	}
	profile.Status = StatusPaused
	if err := s.store.UpdateProfile(ctx, profile); err != nil {
		return err
	}
	s.interruptAll(ctx, buddyID)
	return nil
}

// Resume 恢复伙伴（不重建历史）。
func (s *Service) Resume(ctx context.Context, buddyID string) error {
	mu := s.lock(buddyID)
	mu.Lock()
	defer mu.Unlock()

	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return err
	}
	profile.Status = StatusActive
	return s.store.UpdateProfile(ctx, profile)
}

func (s *Service) interruptAll(ctx context.Context, buddyID string) {
	if link, err := s.store.CanonicalLink(ctx, buddyID); err == nil {
		_ = s.agent.InterruptWithReason(link.SessionID, agentsession.InterruptReasonBuddyStop)
	}
	if links, err := s.store.Links(ctx, buddyID, RoleDelegation); err == nil {
		for _, l := range links {
			_ = s.agent.InterruptWithReason(l.SessionID, agentsession.InterruptReasonBuddyStop)
		}
	}
}

// DeleteResult 描述删除后保留了什么。
type DeleteResult struct {
	BuddyID   string `json:"buddyId"`
	HomeDir   string `json:"homeDir"`
	Workspace string `json:"workspace"`
}

// Delete 删除伙伴：先停、归档主会话、删关联与 Profile。
//
// Home 与 workspace **不删除**：那是用户数据（SOUL、记忆、任务产出），
// 静默删除不可逆。返回路径让调用方提示用户自行处置。
func (s *Service) Delete(ctx context.Context, buddyID string) (DeleteResult, error) {
	mu := s.lock(buddyID)
	mu.Lock()
	defer mu.Unlock()

	home := OpenHome(buddyID)
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return DeleteResult{}, err
	}
	s.interruptAll(ctx, buddyID)
	if link, err := s.store.CanonicalLink(ctx, buddyID); err == nil {
		_ = s.sessions.SetSessionArchived(link.SessionID, true)
	}
	if err := s.store.DeleteProfile(ctx, buddyID); err != nil {
		return DeleteResult{}, err
	}
	// 清掉可能还挂着的 runner，避免已删伙伴的会话继续用旧身份跑。
	s.locks.Delete(buddyID)
	return DeleteResult{BuddyID: buddyID, HomeDir: home.Root, Workspace: home.Workspace}, nil
}

// DistillPersona 把该伙伴的 user/feedback 类记忆蒸馏进 USER.md。
//
// 这是「有些事实必须常驻，不能赌召回」的落点：user 类记忆只能靠每轮
// selector 碰运气选中，选不中伙伴就不知道；而 USER.md 是每轮必注入的
// 常驻槽位。实测某个伙伴有 4 条 user 记忆、USER.md 却是空的。
//
// model 为 nil 时返回 ErrNoPersonaWriter 而不是静默成功：调用方需要知道
// 「没跑」和「跑了但没变化」的区别。
func (s *Service) DistillPersona(ctx context.Context, buddyID string, model loop.ModelClient) (bool, error) {
	if model == nil {
		return false, ErrNoPersonaWriter
	}
	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return false, err
	}
	home := OpenHome(profile.ID)
	memStore, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		return false, fmt.Errorf("buddy: open memory store for persona: %w", err)
	}
	d := NewPersonaDistiller(home, memStore, NewModelPersonaWriter(model))
	return d.Distill(ctx)
}

// DistillPersonaIfNeeded 是 DistillPersona 的节流版本，供轮次收尾等
// 高频时点调用：窗口内直接跳过，不会调用模型。
func (s *Service) DistillPersonaIfNeeded(ctx context.Context, buddyID string, model loop.ModelClient) (bool, error) {
	if model == nil {
		return false, ErrNoPersonaWriter
	}
	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return false, err
	}
	home := OpenHome(profile.ID)
	memStore, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		return false, fmt.Errorf("buddy: open memory store for persona: %w", err)
	}
	d := NewPersonaDistiller(home, memStore, NewModelPersonaWriter(model))
	return d.DistillIfNeeded(ctx)
}

// Orphan 描述一个「库里已没有 Profile、但磁盘上还有 Home」的伙伴遗留。
//
// 为什么需要它：Delete 刻意不删 Home（SOUL、记忆、任务产出都是用户数据，
// 静默删除不可逆），但删完之后那个目录就再没有任何入口能到达 —— 用户看到
// 的现象是「新建伙伴后，旧伙伴的记忆没了」。数据其实还在，只是沉默。
type Orphan struct {
	BuddyID string
	// DisplayName 尽力从 SOUL/Home 里恢复一个可读名字，恢复不出来时为空。
	DisplayName string
	HomeDir     string
	Workspace   string
	// MemoryCount 是该伙伴记忆桶里的事实文件数（不含 MEMORY.md）。
	//
	// 有记忆却孤立，正是最需要让用户知道的情况：那是可以救回来的知识。
	MemoryCount int
}

// ListOrphans 列出磁盘上所有「没有 Profile 但有 Home 目录」的伙伴遗留。
//
// 只读，不修改任何东西：它的用途是让 UI/用户看见这些数据并决定是恢复
// 还是清理，而不是自动替用户做决定。
func (s *Service) ListOrphans(ctx context.Context) ([]Orphan, error) {
	buddiesRoot := filepath.Join(config.AppHome(), "buddies")
	entries, err := os.ReadDir(buddiesRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("buddy: list buddies dir: %w", err)
	}

	out := make([]Orphan, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		// 有 Profile 说明它不是孤儿；GetProfile 报错（含不存在）才继续判断。
		if _, err := s.store.GetProfile(ctx, id); err == nil {
			continue
		}
		home := OpenHome(id)
		if _, statErr := os.Stat(home.Root); statErr != nil {
			continue
		}
		out = append(out, Orphan{
			BuddyID:     id,
			DisplayName: orphanDisplayName(id),
			HomeDir:     home.Root,
			Workspace:   home.Workspace,
			MemoryCount: countBuddyMemories(home.Workspace),
		})
	}
	// 记忆多的排在前面：它们最值得被看见。
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].MemoryCount != out[j].MemoryCount {
			return out[i].MemoryCount > out[j].MemoryCount
		}
		return out[i].BuddyID < out[j].BuddyID
	})
	return out, nil
}

// PurgeOrphan 删除一个孤儿伙伴的 Home 目录（含记忆）。
//
// 两道保护，避免误删活着的伙伴数据：
//  1. 库里仍有 Profile 时拒绝 —— 那不是孤儿，应当走正常的 Delete；
//  2. 只删 buddies/<id> 这一个目录，并且校验它确实位于 buddies 根下。
func (s *Service) PurgeOrphan(ctx context.Context, buddyID string) error {
	id := strings.TrimSpace(buddyID)
	if id == "" || !validBuddyID(id) {
		return fmt.Errorf("buddy: invalid buddy id %q", id)
	}
	if _, err := s.store.GetProfile(ctx, id); err == nil {
		return fmt.Errorf("buddy: %s still has a profile; use Delete instead of PurgeOrphan", id)
	}

	home := OpenHome(id)
	root, err := filepath.Abs(home.Root)
	if err != nil {
		return fmt.Errorf("buddy: resolve home: %w", err)
	}
	buddiesRoot, err := filepath.Abs(filepath.Join(config.AppHome(), "buddies"))
	if err != nil {
		return fmt.Errorf("buddy: resolve buddies root: %w", err)
	}
	// 目录穿越防护：home.Root 必须是 buddies 根的**直接**子目录。
	if filepath.Dir(root) != buddiesRoot {
		return fmt.Errorf("buddy: refusing to purge %q: not a direct child of %q", root, buddiesRoot)
	}
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.RemoveAll(root)
}

// validBuddyID 报告 id 是否是安全的目录名。
func validBuddyID(id string) bool {
	return id == safePathSegment(id) && id != "." && id != ".."
}

// orphanDisplayName 从遗留的 SOUL.md 里尽力恢复一个名字。
func orphanDisplayName(buddyID string) string {
	soul, err := OpenHome(buddyID).Soul()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(soul, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

// countBuddyMemories 数一个伙伴 workspace 的记忆桶里有多少条事实文件。
func countBuddyMemories(workspace string) int {
	dir := config.ProjectMemoryDir(memstore.ComputeProjectHash(workspace))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".md") || name == "MEMORY.md" {
			continue
		}
		n++
	}
	return n
}

// UpdateInput 是伙伴资料的增量更新。
type UpdateInput struct {
	DisplayName *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Avatar      *string `json:"avatar,omitempty"`
	Status      *Status `json:"status,omitempty"`
}

// Update 更新伙伴资料；改名时同步重命名主会话。
func (s *Service) Update(ctx context.Context, buddyID string, in UpdateInput) (*Profile, error) {
	mu := s.lock(buddyID)
	mu.Lock()
	defer mu.Unlock()

	profile, err := s.store.GetProfile(ctx, buddyID)
	if err != nil {
		return nil, err
	}
	renamed := false
	if in.DisplayName != nil {
		name := strings.TrimSpace(*in.DisplayName)
		if name == "" {
			return nil, fmt.Errorf("buddy: name cannot be empty")
		}
		if name != profile.DisplayName {
			profile.DisplayName = name
			profile.Version++
			renamed = true
		}
	}
	if in.Description != nil {
		profile.Description = strings.TrimSpace(*in.Description)
	}
	if in.Avatar != nil {
		profile.Avatar = strings.TrimSpace(*in.Avatar)
	}
	if in.Status != nil {
		if !in.Status.Valid() {
			return nil, fmt.Errorf("buddy: invalid status %q", *in.Status)
		}
		profile.Status = *in.Status
	}
	if err := s.store.UpdateProfile(ctx, profile); err != nil {
		return nil, err
	}
	if renamed {
		if link, err := s.store.CanonicalLink(ctx, buddyID); err == nil {
			_ = s.sessions.RenameSession(link.SessionID, profile.DisplayName)
		}
	}
	return profile, nil
}

// Files 是伙伴 Home 里可编辑的三个文本槽。
type Files struct {
	Soul        string `json:"soul"`
	UserProfile string `json:"userProfile"`
	Overlay     string `json:"overlay"`
}

// Files 读取伙伴的身份/画像/overlay。
func (s *Service) Files(ctx context.Context, buddyID string) (Files, error) {
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return Files{}, err
	}
	home := OpenHome(buddyID)
	soul, err := home.Soul()
	if err != nil {
		return Files{}, err
	}
	user, err := home.UserProfile()
	if err != nil {
		return Files{}, err
	}
	overlay, err := home.Overlay()
	if err != nil {
		return Files{}, err
	}
	return Files{Soul: soul, UserProfile: user, Overlay: overlay}, nil
}

// FilesPatch 是文本槽的增量更新。
type FilesPatch struct {
	Soul        *string `json:"soul,omitempty"`
	UserProfile *string `json:"userProfile,omitempty"`
	Overlay     *string `json:"overlay,omitempty"`
}

// UpdateFiles 写入 Home 文本槽（下一轮生效）。
func (s *Service) UpdateFiles(ctx context.Context, buddyID string, patch FilesPatch) error {
	if _, err := s.store.GetProfile(ctx, buddyID); err != nil {
		return err
	}
	home := OpenHome(buddyID)
	if patch.Soul != nil {
		if err := home.WriteSoul(*patch.Soul); err != nil {
			return err
		}
	}
	if patch.UserProfile != nil {
		if err := home.WriteUserProfile(*patch.UserProfile); err != nil {
			return err
		}
	}
	if patch.Overlay != nil {
		if err := home.WriteOverlay(*patch.Overlay); err != nil {
			return err
		}
	}
	return nil
}

// HomeDir 返回伙伴 Home 路径（管理接口展示用）。
func (s *Service) HomeDir(buddyID string) string {
	return OpenHome(buddyID).Root
}

// toolsetVersion 是伙伴工具面的版本号；工具语义变了要让 revision 失效。
const toolsetVersion = "buddy-tools-v1"

// RunnerOverlay 让某个会话用伙伴的装配运行：
//   - canonical 会话：伙伴提示词 + 伙伴技能 + 跨会话工具；
//   - delegation 会话：普通装配 + ReportToBuddy。
func (s *Service) RunnerOverlay(sessionID string) (agent.SessionOverlay, bool) {
	if s == nil || sessionID == "" {
		return agent.SessionOverlay{}, false
	}
	ctx := context.Background()
	link, err := s.store.LinkForSession(ctx, sessionID)
	if err != nil {
		return agent.SessionOverlay{}, false
	}
	profile, err := s.store.GetProfile(ctx, link.BuddyID)
	if err != nil {
		return agent.SessionOverlay{}, false
	}
	home := OpenHome(profile.ID)

	switch link.Role {
	case RoleCanonical:
		soul, _ := home.Soul()
		userProfile, _ := home.UserProfile()
		overlay, _ := home.Overlay()
		instructions := ""
		if loaded, err := config.LoadUserInstructions(); err == nil {
			instructions = loaded.Content
		}
		var global *skills.Registry
		if s.globalSkills != nil {
			global = s.globalSkills()
		}
		skillReg, skillPrompt := home.SkillRegistry(global)

		stable, ctxText := BuildPrompt(PromptInput{
			DisplayName:      profile.DisplayName,
			Soul:             soul,
			UserProfile:      userProfile,
			Overlay:          overlay,
			UserInstructions: instructions,
			HomeDir:          home.Root,
			Workspace:        home.Workspace,
		})
		systemPrompt := stable
		if ctxText != "" {
			systemPrompt += "\n\n" + ctxText
		}

		return agent.SessionOverlay{
			Revision:             home.Revision(skillPrompt) + "|" + toolsetVersion,
			SystemPromptOverride: systemPrompt,
			SkillsPromptOverride: skillPrompt,
			Tools:                s.buddyTools(profile, link.SessionID, skillReg),
		}, true

	case RoleDelegation:
		canonical, err := s.store.CanonicalLink(ctx, link.BuddyID)
		if err != nil {
			return agent.SessionOverlay{}, false
		}
		return agent.SessionOverlay{
			Revision:          "delegation|" + profile.ID + "|" + canonical.SessionID,
			SystemPromptExtra: delegationReportGuidance(profile.DisplayName),
			Tools:             []tools.Tool{newReportToBuddyTool(s, profile.ID, canonical.SessionID, sessionID)},
		}, true
	}
	return agent.SessionOverlay{}, false
}

// delegationReportGuidance 是追加在委派任务基础提示词后的回报要求。
func delegationReportGuidance(buddyName string) string {
	name := strings.TrimSpace(buddyName)
	if name == "" {
		name = "伙伴"
	}
	return "# 你的来源\n\n" +
		"本任务由伙伴「" + name + "」开启。完成工作、被阻塞、需要用户决策或失败时，" +
		"调用 ReportToBuddy 把结果发回它的对话；不要等用户来问。"
}

// truncateRunes 按字符截断，避免切坏多字节字符。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// ensureWorkspace 校验执行目录存在（不静默创建，避免任务落到错地方）。
func ensureWorkspace(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("buddy: workspace path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("buddy: workspace %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("buddy: workspace %s is not a directory", abs)
	}
	return abs, nil
}
