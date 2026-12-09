// Package remote 是手机远控的「凭据层」：生成、持久化与轮换 capability 串。
//
// 为什么需要它（而不是直接复用 config.json）：
//
//   - capability 串是**等同桌面完全控制权**的凭据（持有它就能提交 prompt、
//     跑终端命令、批准工具调用）。它必须与 config.json 分开存放——config.json
//     会被用户手改、被插件（如 Magpie）频繁改写、被 WatchConfig 热更新轮询，
//     混在一起会让「轮换」与「热更新」互相干扰，也扩大了凭据的暴露面。
//
//   - 落盘必须 0600（对齐 internal/config 的既有约定）。同机其他账号读到
//     remote.json 就等于拿到了桌面的远程控制权。
//
// 设计边界（与 docs/status/remote-control-implementation-plan-2026-11-27.md 对齐）：
//
//   - 这里是**唯一**能生成/吊销 capability 的地方。网关只持有内存副本，
//     桌面通过控制连接上报；网关重启后靠桌面重新上报恢复，不做持久化。
//
//   - 一台设备一个 capability，互不影响；轮换一台只让它自己失效。
//
//   - 不做账号体系。凭据形态是 Capability URL（`/c/<capability>/`），
//     谁持有谁就能连——这正是 paseo 配对链接的模型，也是本方案刻意的简化。
package remote

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// RemoteFileName 是凭据与设备表的落盘文件名（位于 AppHome 下）。
const RemoteFileName = "remote.json"

// CapabilityBytes 是 capability 串的随机字节数。
//
// 选 32 字节（256 位）的理由：base64url 编码后 43 字符，熵远超暴力枚举范围；
// 同时短到能放进路径段与二维码，扫码后手机端也不至于长到难粘贴。
// 对比 paseo 的 serverId 只有 9 字节（12 字符）——那是**路由标识**、不是授权凭据，
// 本方案的串同时承担两者，所以必须取更长。
const CapabilityBytes = 32

// DeviceIDBytes 是设备 ID 的随机字节数。6 字节 → 8 个 base64url 字符，
// 只用于人读（手机列表里区分设备），不参与授权判定。
const DeviceIDBytes = 6

// ErrNoDevice 表示指定 deviceId 在设备表里不存在。
var ErrNoDevice = errors.New("remote: device not found")

// ErrEmptyCapability 表示传入的 capability 为空或长度不合法。
var ErrEmptyCapability = errors.New("remote: capability is empty or malformed")

// ErrDisabled 表示远控总开关关闭时尝试了需要开启的操作。
var ErrDisabled = errors.New("remote: remote control is disabled")

// Device 是一台已配对的手机。
type Device struct {
	// DeviceID 是短期可读标识（dev_xxxxxxxx），仅用于展示与人工排查。
	DeviceID string `json:"deviceId"`
	// Label 是手机上报的名字（如 "Pixel 9"）。用户未填时为空。
	Label string `json:"label,omitempty"`
	// Capability 是这台设备唯一的凭据串。泄露即等于该设备的控制权。
	Capability string `json:"capability"`
	// Generation 是轮换世代。网关只接受与桌面当前上报值一致的世代，
	// 因此轮换后旧串在**下一次控制连接同步**时即失效。
	Generation uint64 `json:"generation"`
	// CreatedAt 是配对时间，用于 UI 排序。
	CreatedAt time.Time `json:"createdAt"`
	// LastSeenAt 是最近一次被网关观察到活跃的时间。
	// 由桌面在收到网关 `connected` 事件时回写；零值表示从未连接过。
	LastSeenAt time.Time `json:"lastSeenAt,omitempty"`

	// Approved 表示这台设备已被用户在本机批准。
	//
	// # 为什么需要它
	//
	// capability 是唯一凭据，而它可能泄露（截图、日志、剪贴板、转发的聊天记录）。
	// 泄露之后「知道串的人就是这台设备」——桌面无法分辨。批准机制把
	// 「知道串」与「被允许使用」分开：串只够发起请求，用起来还要人点头。
	//
	// # 升级兼容
	//
	// 旧数据没有这些字段。为了不让升级打断已在用的设备，
	// [Device.IsApproved] 把「早于 [ApprovalCutover] 创建」的设备也视为已批准。
	Approved bool `json:"approved,omitempty"`
	// ApprovedAt 是批准时间；零值表示尚未批准。
	ApprovedAt time.Time `json:"approvedAt,omitempty"`
	// ApprovedFrom 是批准时的来源（网关观察到的客户端地址），仅用于展示。
	ApprovedFrom string `json:"approvedFrom,omitempty"`
}

// ApprovalCutover 是「设备准入」上线的分界时间。
//
// 早于它创建的设备视为已批准（升级兼容）；之后创建的一律从未批准开始。
// 用固定时间而不是「首次运行时间」：多台机器、多次升级的判断才一致。
var ApprovalCutover = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

// IsApproved 报告这台设备是否可以使用。
//
// 除了 Approved 标志，还接受「早于分界时间创建」的旧设备——
// 两者合起来才是完整判据，避免只读 Approved 时把升级前的设备锁在门外。
func (d Device) IsApproved() bool {
	if d.Approved {
		return true
	}
	return !d.CreatedAt.IsZero() && d.CreatedAt.Before(ApprovalCutover)
}

// PendingApproval 报告这台设备是否在等待批准。
func (d Device) PendingApproval() bool { return !d.IsApproved() }

// Approve 把设备标记为已批准，记录时间与来源。
// 重复调用是幂等的（保留首次批准的时间与来源）。
func (d *Device) Approve(from string, at time.Time) {
	if d.IsApproved() {
		return
	}
	d.Approved = true
	d.ApprovedAt = at.UTC()
	d.ApprovedFrom = from
}

// State 是 remote.json 的完整内容。
type State struct {
	// Enabled 是远控总开关。关闭时不生成新串、不接受连接，
	// 但**保留**既有设备条目（重新开启后旧设备仍然可用，
	// 除非用户显式吊销——这与「关闭功能」不等于「撤销授权」的直觉一致）。
	Enabled bool `json:"enabled"`
	// Gateway 是网关的桌面控制端点（如 wss://cofellow-gateway.your-domain.example/agent）。
	// 为空表示尚未配置。
	Gateway string `json:"gateway,omitempty"`
	// Devices 是已配对设备表，按 CreatedAt 排序（见 normalize）。
	Devices []Device `json:"devices"`

	// LANAccess 表示是否允许局域网直连内嵌 web。
	//
	// 与 Enabled 是两个独立开关，组合起来是三种可用形态：
	//   - Enabled=false, LANAccess=false：不监听任何端口
	//   - Enabled=false, LANAccess=true ：只在本机局域网可用（不连网关）
	//   - Enabled=true               ：经网关从外网可用（LANAccess 叠加则两条路都通）
	//
	// 分开的原因：用户可能只想在同一 WiFi 下的手机/平板上用，不想把机器
	// 暴露到公网网关；也可能相反。合并成一个开关就表达不了这两种意图。
	LANAccess bool `json:"lanAccess,omitempty"`
	// LANPort 是局域网模式监听的端口。0 表示用默认端口（5735）。
	//
	// 单独可配的原因：5735 可能已被 cmd/web 或其他实例占用，
	// 而局域网访问要求端口稳定可输入，不能像回环模式那样用 0 让内核随机分配。
	LANPort int `json:"lanPort,omitempty"`
}

// GenerateCapability 生成一条新的 capability 串（43 字符 base64url）。
func GenerateCapability() (string, error) {
	return randomToken(CapabilityBytes)
}

// generateDeviceID 生成一个可读的设备标识（dev_xxxxxxxx）。
func generateDeviceID() (string, error) {
	s, err := randomToken(DeviceIDBytes)
	if err != nil {
		return "", err
	}
	return "dev_" + s, nil
}

// randomToken 生成 n 字节随机数的 base64url（无填充）编码。
//
// 用 crypto/rand 而非 math/rand：这串是授权凭据，可预测性即等于越权。
func randomToken(nBytes int) (string, error) {
	if nBytes <= 0 {
		return "", ErrEmptyCapability
	}
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("remote: read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Load 读取 remote.json；文件不存在时返回零值状态（Enabled=false、无设备），
// 且**不是错误**——首次运行就该是这个样子。
// Load 读取 remote.json；文件不存在时返回零值状态（Enabled=false、无设备），
// 且**不是错误**——首次运行就该是这个样子。
func Load() (State, error) {
	path := resolveStatePath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("remote: read %s: %w", path, err)
	}

	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		// 解析失败必须报错而不是回落零值：把半截 JSON 当成「没有设备」会
		// 静默吊销全部已配对设备，用户下次发现手机连不上却不知道为什么。
		// 与 internal/config 的既有做法一致（那边也把解析失败改为返回错误）。
		return State{}, fmt.Errorf("remote: parse %s: %w", path, err)
	}
	st.normalize()
	return st, nil
}

// Save 原子写回 remote.json 并固定 0600。
//
// 顺序与 internal/config.SaveConfig 一致：同目录 CreateTemp → 显式 chmod 0600
// → 写内容 → rename 替换。显式 chmod 不能省：rename 会换 inode，
// 不设权限会落到 umask 默认值（常见 0644），同机其他账号即可读到 capability。
func Save(st State) error {
	path := resolveStatePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("remote: create %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("remote: marshal: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, ".remote-tmp-*")
	if err != nil {
		return fmt.Errorf("remote: create temp: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("remote: chmod temp: %w", err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("remote: write temp: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("remote: close temp: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("remote: rename: %w", err)
	}
	return nil
}

// AddDevice 生成并追加一台新设备，返回该设备与更新后的状态。
//
// 调用方负责 Save。这样拆分是为了让「生成」与「落盘」可分别测试，
// 也避免在持锁状态下做 IO（见 RotateDevice 的注释）。
func AddDevice(st State, label string) (State, Device, error) {
	capability, err := GenerateCapability()
	if err != nil {
		return st, Device{}, err
	}
	deviceID, err := generateDeviceID()
	if err != nil {
		return st, Device{}, err
	}

	dev := Device{
		DeviceID:   deviceID,
		Label:      label,
		Capability: capability,
		Generation: 1,
		CreatedAt:  time.Now().UTC(),
	}
	st.Devices = append(st.Devices, dev)
	return st, dev, nil
}

// RotateDevice 重新生成指定设备的 capability，并把世代 +1。
//
// 轮换的语义：旧串立刻作废。实现上不靠网关主动踢连接，而是靠
// Generation 递增——桌面下一次把状态同步给网关时，网关发现世代不符即拒绝旧串。
// 这样即使网关短暂离线也不会出现「旧串还能用」的窗口被无限延长。
func RotateDevice(st State, deviceID string) (State, Device, error) {
	idx := -1
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return st, Device{}, fmt.Errorf("%w: %s", ErrNoDevice, deviceID)
	}

	capability, err := GenerateCapability()
	if err != nil {
		return st, Device{}, err
	}

	st.Devices[idx].Capability = capability
	st.Devices[idx].Generation++
	st.Devices[idx].LastSeenAt = time.Time{} // 新串尚未被验证过，旧活跃时间不再可信
	return st, st.Devices[idx], nil
}

// RemoveDevice 从设备表移除一台设备（吊销）。不存在时返回 ErrNoDevice。
func RemoveDevice(st State, deviceID string) (State, error) {
	idx := -1
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return st, fmt.Errorf("%w: %s", ErrNoDevice, deviceID)
	}
	st.Devices = append(st.Devices[:idx], st.Devices[idx+1:]...)
	return st, nil
}

// FindByCapability 按 capability 串查设备。返回设备副本与是否命中。
//
// 返回副本而不是指针：调用方多半要跨协程使用（网关转发、UI 展示），
// 共享指针会让「轮换」与「读取」在无锁情况下互相踩。
func FindByCapability(st State, capability string) (Device, bool) {
	if capability == "" {
		return Device{}, false
	}
	for _, d := range st.Devices {
		if d.Capability == capability {
			return d, true
		}
	}
	return Device{}, false
}

// TouchDevice 把 LastSeenAt 更新为指定时间（传零值则用当前时间）。
// 找不到设备时返回 ErrNoDevice。调用方负责 Save。
func TouchDevice(st State, deviceID string, at time.Time) (State, error) {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			st.Devices[i].LastSeenAt = at
			return st, nil
		}
	}
	return st, fmt.Errorf("%w: %s", ErrNoDevice, deviceID)
}

// normalize 收敛状态里的可推导字段。
//
// 目前只做设备表排序（按 CreatedAt 升序，相等时按 DeviceID 保证稳定）。
// 排序的意义：UI 的设备列表与网关的同步帧都没必要各自再排序一遍，
// 也不该依赖 JSON 里的偶然顺序。
func (s *State) normalize() {
	if len(s.Devices) > 1 {
		sort.SliceStable(s.Devices, func(i, j int) bool {
			if s.Devices[i].CreatedAt.Equal(s.Devices[j].CreatedAt) {
				return s.Devices[i].DeviceID < s.Devices[j].DeviceID
			}
			return s.Devices[i].CreatedAt.Before(s.Devices[j].CreatedAt)
		})
	}
}

// ValidCapability 判断一条串是否形如合法的 capability（长度与字符集）。
//
// 用途：网关收到 `/c/<cap>/` 时先用它做格式筛查，避免对每条垃圾请求
// 都去查表（也避免把明显非法的超长路径写进日志）。
func ValidCapability(s string) bool {
	return len(s) == CapabilityEncodedLen() && isBase64URL(s)
}

// CapabilityEncodedLen 返回给定字节数对应的 base64url（无填充）长度。
func CapabilityEncodedLen() int {
	return base64.RawURLEncoding.EncodedLen(CapabilityBytes)
}

// isBase64URL 判断字符串是否只由 base64url 字符组成。
func isBase64URL(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return s != ""
}
