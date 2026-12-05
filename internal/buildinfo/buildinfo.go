// buildinfo.go：编译期注入的常量。
//
// 为什么用 ldflags 而不是配置文件：
//
//   - 网关地址是本项目的**部署事实**，不是运行时偏好。用户的服务器域名
//     在打包时就确定了，让它出现在 config.json 只会让「为什么我改了不生效」
//     这类问题变成常态（而且 config.json 会被插件/热更新频繁改写）。
//
//   - 手机配对链接要出现在二维码里，而二维码是**桌面 GUI 生成的**。
//     地址若来自用户可改的配置，扫错码的排查成本很高（手机连到别的地方）。
//
// 注入方式（Makefile / 打包脚本里）：
//
//	go build -ldflags "-X 'liyp.cc/cofellow/internal/buildinfo.GatewayURL=wss://...'" ./cmd/app
//
// 未注入时回落到下面的默认值——保证 `go build ./...` 永远能编过
// （AGENTS.md 铁律 1 的验证命令不能因为缺 ldflags 而失败）。
package buildinfo

import "strings"

// Version 是应用版本，可由 ldflags 覆盖。
// 留空时由调用方回落到 "dev"（见 EffectiveVersion）。
var Version = ""

// GatewayURL 是网关的桌面控制端点，可由 ldflags 覆盖。
//
// 默认值指向作者的部署；下游构建应显式覆盖。
var GatewayURL = "wss://cofellow-gateway.your-domain.example/agent"

// EffectiveVersion 返回可供展示的版本号。
func EffectiveVersion() string {
	if Version == "" {
		return "dev"
	}
	return Version
}

// DisplayVersion 返回带 v 前缀的展示版本。
//
// 为什么单独一个函数：桌面设置页、关于页与手机设置页都要显示版本，
// 但 ldflags 注入的可能是 "0.2.0" 也可能是 "v0.2.0"。集中在这里去掉
// 重复前缀，避免各处分叉（此前是两处硬编码 "v0.1.0" / "1.0.0"）。
// dev 构建不补前缀，显示 "dev" 比 "vdev" 更易读。
func DisplayVersion() string {
	v := strings.TrimSpace(EffectiveVersion())
	if v == "" || v == "dev" {
		return "dev"
	}
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}
