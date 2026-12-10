// Package remote 是手机/浏览器远控的「凭据层」：配对码与设备白名单的生成与持久化。
//
// # 模型（一码多设备）
//
// 一台桌面只持有一枚**配对码**（PairingCode），所有设备共用它接入：
//
//	<网关或局域网>/c/<pairingCode>/...
//
// 配对码只决定「能不能够到这台桌面」，不决定「这台设备能不能用」。
// 每台设备（手机 App 的一次安装、浏览器的一个 clientId）各自上报一个稳定的
// 设备 ID；桌面按设备 ID 维护白名单：
//
//   - 第一次见到的设备 ID → 自动登记为「待批准」，手机/浏览器看到「等待你允许」；
//   - 用户在桌面点「允许」→ 该设备进入白名单，之后直接可用；
//   - 「吊销」只影响这一台设备，其它设备继续用同一个配对码；
//   - 「重置配对码」换一条新码，旧链接全部失效（已批准设备重新配对后仍是已批准）。
//
// 这与「一设备一凭据」的旧模型相对：旧模型每台设备一条 capability、无法共用
// 链接、也无法区分「谁知道码」与「谁被批准」。新模型把两件事拆开，正好对齐
// 用户设想的 Plex 式设备管理。
//
// # 为什么配对码要单独落盘（而不是放 config.json）
//
// 配对码等同桌面完全控制权（提交 prompt、跑终端、批准工具）。它必须与
// config.json 分开：config.json 会被用户手改、被插件频繁改写、被 WatchConfig
// 热更新轮询，混在一起会让「重置」与「热更新」互相干扰，也扩大暴露面。
// remote.json 固定 0600：同机其他账号读到它就等于拿到桌面远程控制权。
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

// RemoteFileName 是配对码与设备白名单的落盘文件名（位于 AppHome 下）。
const RemoteFileName = "remote.json"

// PairingCodeBytes 是配对码的随机字节数。
//
// 选 32 字节（256 位）：base64url 后 43 字符，熵远超暴力枚举；短到能进路径段
// 与二维码，扫码后也不至于长到难粘贴。对比 paseo 的 serverId 只有 9 字节
// （12 字符）——那是路由标识，我们的码同时承担授权，所以必须更长。
const PairingCodeBytes = 32

// ErrNoDevice 表示指定 deviceId 在设备表里不存在。
var ErrNoDevice = errors.New("remote: device not found")

// ErrEmptyCapability 表示传入的配对码为空或长度不合法。
var ErrEmptyCapability = errors.New("remote: capability is empty or malformed")

// 设备类型（Kind）。
const (
	// KindMobile 是原生手机客户端（RN）。
	KindMobile = "mobile"
	// KindWeb 是浏览器 / Web 端（含经网关的 WebView）。
	KindWeb = "web"
)

// Device 是白名单里的一台设备。
//
// DeviceID 由客户端上报（手机安装 ID / 浏览器 clientId），在给定安装里稳定。
// 它**不是**授权凭据：授权靠配对码（能连上）＋ Approved（被允许）。所以
// 即使 DeviceID 可被伪造，伪造者也要先拿到配对码；而拿到配对码后能否使用
// 仍取决于这台设备 ID 是否在白名单里。
type Device struct {
	// DeviceID 是客户端上报的稳定安装标识（如 inst_xxxx / web_xxxx）。
	DeviceID string `json:"deviceId"`
	// Name 是展示名：手机未上报型号时用 UA，Web 端用 UA 归纳。
	Name string `json:"name,omitempty"`
	// Kind 是设备类型：mobile / web。
	Kind string `json:"kind,omitempty"`
	// UserAgent 是最近一次看到的 UA（换端/升级后随之更新，仅展示）。
	UserAgent string `json:"userAgent,omitempty"`
	// RemoteAddr 是最近一次看到的网络来源（网关/局域网侧地址，仅展示）。
	RemoteAddr string `json:"remoteAddr,omitempty"`
	// CreatedAt 是首次出现时间，用于排序。
	CreatedAt time.Time `json:"createdAt"`
	// LastSeenAt 是最近一次活跃时间；零值表示从未连接过。
	LastSeenAt time.Time `json:"lastSeenAt,omitempty"`

	// Approved 表示这台设备已被用户在本机批准。
	//
	// 分开「知道配对码」与「被允许」是这套模型的核心：配对码会泄露
	// （截图、日志、转发的聊天记录），而批准只能由本机的人点。
	Approved bool `json:"approved,omitempty"`
	// ApprovedAt 是批准时间；零值表示尚未批准。
	ApprovedAt time.Time `json:"approvedAt,omitempty"`
	// ApprovedFrom 是批准时的来源（仅展示）。
	ApprovedFrom string `json:"approvedFrom,omitempty"`

	// legacyCapability 仅用于**读取旧格式**（每设备一条 capability）时提取
	// 配对码。迁移后清空、从不写回（见 normalizeMigration）。
	legacyCapability string
}

// IsApproved 报告这台设备是否可以使用。
func (d Device) IsApproved() bool { return d.Approved }

// PendingApproval 报告这台设备是否在等待批准。
func (d Device) PendingApproval() bool { return !d.Approved }

// Approve 把设备标记为已批准，记录时间与来源。重复调用幂等。
func (d *Device) Approve(from string, at time.Time) {
	if d.Approved {
		return
	}
	d.Approved = true
	d.ApprovedAt = at.UTC()
	d.ApprovedFrom = from
}

// DeviceInfo 是客户端一次请求里携带的设备身份信息。
//
// 全部字段都是客户端可控的「声明」，不参与授权判定本身；它们只用于
// 登记、展示与更新白名单条目的描述。授权只看 DeviceID 是否 Approved。
type DeviceInfo struct {
	DeviceID   string
	Name       string
	Kind       string
	UserAgent  string
	RemoteAddr string
}

// State 是 remote.json 的完整内容。
type State struct {
	// Enabled 是远控总开关（经网关从外网可达）。关闭时保留配对码与设备表。
	Enabled bool `json:"enabled"`
	// Gateway 是网关的桌面控制端点（如 wss://cofellow-gateway.your-domain.example/agent）。
	Gateway string `json:"gateway,omitempty"`
	// PairingCode 是所有设备共用的接入凭据。泄露即等于「能够到这台桌面」。
	PairingCode string `json:"pairingCode,omitempty"`
	// Devices 是设备白名单，按 CreatedAt 排序（见 normalize）。
	Devices []Device `json:"devices"`

	// LANAccess 表示是否允许局域网直连内嵌 web。
	//
	// 与 Enabled 独立，组合出三种可用形态：
	//   - Enabled=false, LANAccess=false：不监听任何端口
	//   - Enabled=false, LANAccess=true ：只在本机局域网可用（不连网关）
	//   - Enabled=true               ：经网关从外网可用（LANAccess 叠加则两条路都通）
	LANAccess bool `json:"lanAccess,omitempty"`
	// LANPort 是局域网模式监听的端口。0 表示默认端口（5735）。
	LANPort int `json:"lanPort,omitempty"`
}

// GeneratePairingCode 生成一条新的配对码（43 字符 base64url）。
func GeneratePairingCode() (string, error) {
	return randomToken(PairingCodeBytes)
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

// EnsurePairingCode 确保状态里有一条合法的配对码，缺则生成并返回是否新建。
//
// 调用方负责 Save。开关打开、首次启动、旧数据迁移都会走到这里。
func EnsurePairingCode(st State) (State, bool, error) {
	if ValidPairingCode(st.PairingCode) {
		return st, false, nil
	}
	code, err := GeneratePairingCode()
	if err != nil {
		return st, false, err
	}
	st.PairingCode = code
	return st, true, nil
}

// ResetPairingCode 换一条新的配对码。
//
// 语义：旧链接全部失效。**保留**设备白名单——已批准设备拿到新链接重新配对后
// 仍是已批准，不必再次点头；这对应「换把锁，但不驱逐屋子里的人」。想连人也
// 清空，用户可逐个吊销。
func ResetPairingCode(st State) (State, string, error) {
	code, err := GeneratePairingCode()
	if err != nil {
		return st, "", err
	}
	st.PairingCode = code
	return st, code, nil
}

// RegisterDevice 按设备 ID upsert 白名单条目，返回更新后的状态与该设备。
//
// 语义：
//   - 设备 ID 已存在：刷新名称/UA/来源/最后活跃，返回既有条目（含批准状态）；
//   - 设备 ID 未见：新建一条**未批准**设备，返回待批准条目。
//
// 返回 Device 是副本，调用方据 Approved 决定放行与否。created 表示这次是否
// 新建（UI 可据此提示「有新的设备请求接入」）。
func RegisterDevice(st State, info DeviceInfo, at time.Time) (State, Device, bool) {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	for i := range st.Devices {
		d := &st.Devices[i]
		if d.DeviceID != info.DeviceID {
			continue
		}
		if info.Name != "" {
			d.Name = info.Name
		}
		if info.Kind != "" {
			d.Kind = info.Kind
		}
		if info.UserAgent != "" {
			d.UserAgent = info.UserAgent
		}
		if info.RemoteAddr != "" {
			d.RemoteAddr = info.RemoteAddr
		}
		d.LastSeenAt = at
		return st, *d, false
	}
	dev := Device{
		DeviceID:   info.DeviceID,
		Name:       info.Name,
		Kind:       info.Kind,
		UserAgent:  info.UserAgent,
		RemoteAddr: info.RemoteAddr,
		CreatedAt:  at,
		LastSeenAt: at,
	}
	st.Devices = append(st.Devices, dev)
	return st, dev, true
}

// FindDevice 按设备 ID 查白名单条目。返回副本与是否命中。
func FindDevice(st State, deviceID string) (Device, bool) {
	for _, d := range st.Devices {
		if d.DeviceID == deviceID {
			return d, true
		}
	}
	return Device{}, false
}

// ApproveDevice 批准一台待准入设备，返回更新后的状态。找不到返回 ErrNoDevice。
func ApproveDevice(st State, deviceID, from string) (State, error) {
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			st.Devices[i].Approve(from, time.Now())
			return st, nil
		}
	}
	return st, fmt.Errorf("%w: %s", ErrNoDevice, deviceID)
}

// RemoveDevice 从白名单移除一台设备（吊销）。不存在时返回 ErrNoDevice。
func RemoveDevice(st State, deviceID string) (State, error) {
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			st.Devices = append(st.Devices[:i], st.Devices[i+1:]...)
			return st, nil
		}
	}
	return st, fmt.Errorf("%w: %s", ErrNoDevice, deviceID)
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

// Load 读取 remote.json；文件不存在时返回零值状态，且**不是错误**。
//
// 读入后会做旧数据迁移：如果文件是「每设备一条 capability」的旧格式
// （没有 PairingCode），取第一台设备的 capability 作为配对码，并清空旧设备表
// ——旧设备条目没有客户端上报的安装 ID，永远匹配不上，留着只会是幽灵行。
// 迁移后写回一次，保证下次读到的就是新格式。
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
		// 静默吊销全部设备。与 internal/config 的既有做法一致。
		return State{}, fmt.Errorf("remote: parse %s: %w", path, err)
	}
	migrated := st.normalizeMigration()
	st.normalize()
	if migrated {
		// 迁移是幂等的；写回失败只影响「下次还要迁一次」，不阻断使用。
		_ = Save(st)
	}
	return st, nil
}

// normalizeMigration 处理旧格式（每设备一条 capability）。
//
// 通过 legacyCapability 字段识别：旧 JSON 的 Device 里有 capability 字段。
// 返回是否发生了迁移（需要写回）。
func (s *State) normalizeMigration() bool {
	legacy := false
	for _, d := range s.Devices {
		if d.legacyCapability != "" {
			legacy = true
			break
		}
	}
	if !legacy {
		return false
	}
	// 旧格式里所有设备共用同一台桌面；取第一条 capability 作为配对码。
	if s.PairingCode == "" {
		for _, d := range s.Devices {
			if d.legacyCapability != "" {
				s.PairingCode = d.legacyCapability
				break
			}
		}
	}
	// 旧设备条目没有客户端安装 ID，永远匹配不上新请求 → 清空（用户会看到
	// 设备重新出现并需批准一次；配对码沿用，链接/二维码不变，不必重新扫码）。
	s.Devices = nil
	// 旧 capability 若不是合法配对码长度，交给 EnsurePairingCode 兜底重新生成。
	if s.PairingCode != "" && !ValidPairingCode(s.PairingCode) {
		s.PairingCode = ""
	}
	return true
}

// legacyDevice 是旧格式的 Device（每设备一条 capability），仅用于反序列化迁移。
type legacyDevice struct {
	Capability string `json:"capability"`
}

// UnmarshalJSON 让 Device 能读取旧格式里的 capability 字段（存进 legacyCapability，
// 不写回）。这是迁移旧 remote.json 的唯一入口。
func (d *Device) UnmarshalJSON(data []byte) error {
	type alias Device
	aux := struct {
		*alias
		Capability string `json:"capability,omitempty"`
	}{alias: (*alias)(d)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	d.legacyCapability = aux.Capability
	return nil
}

// Save 原子写回 remote.json 并固定 0600。
//
// 顺序：同目录 CreateTemp → 显式 chmod 0600 → 写内容 → rename 替换。
// 显式 chmod 不能省：rename 会换 inode，不设权限会落到 umask 默认值
// （常见 0644），同机其他账号即可读到配对码。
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

// normalize 收敛状态里的可推导字段：设备表按 CreatedAt 升序排序。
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

// ValidPairingCode 判断一条码是否形如合法配对码（长度与字符集）。
//
// 网关/局域网收到 `/c/<code>/` 时先用它做格式筛查，避免对每条垃圾请求
// 都查表（也避免把明显非法的超长路径写进日志）。
func ValidPairingCode(s string) bool {
	return len(s) == PairingCodeEncodedLen() && isBase64URL(s)
}

// ValidPairingCodeLenient 放宽长度上下限，供客户端配对链接解析使用
// （链接里的码段只做粗筛，真正校验在桌面侧）。
func ValidPairingCodeLenient(s string) bool {
	return len(s) >= 20 && len(s) <= 128 && isBase64URL(s)
}

// PairingCodeEncodedLen 返回给定字节数对应的 base64url（无填充）长度。
func PairingCodeEncodedLen() int {
	return base64.RawURLEncoding.EncodedLen(PairingCodeBytes)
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
