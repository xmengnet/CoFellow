package im

// registry.go：平台 → 适配器构造器的注册表。
//
// 宿主（host.go）只认 AdapterFactory，具体是哪个平台由这张表回答。
// 这样加平台只改这里一行，宿主与配置层都不用动。

import (
	"fmt"
)

// adapterBuilders 是**运行时**覆盖表，只由测试写入（HostConfig.Factory 之外
// 的第二种注入方式）。生产构造器不放这里。
//
// 用注册表而不是 switch：测试可以在此之上注入假适配器，
// 保持显式（见 builtinAdapters）。
var adapterBuilders = map[string]AdapterFactory{}

// builtinFactories 是随二进制编译进来的平台实现。
//
// 刻意用静态 map 而不是 init() 注册：init 的生效依赖「那个文件被编译进来」
// 这种隐式事实，一旦有人挪走 platform 文件或加了 build tag，表现是
// 「机器人静默不上线」而不是编译错误。写成 map 后，删掉实现文件会立刻
// 编译失败——这正是我们要的失败方式。
var builtinFactories = map[string]AdapterFactory{
	PlatformTelegram: newTelegramAdapter,
}

// registerAdapter 注册某平台的构造器。同平台重复注册以最后一次为准
// （测试里替换实现用），因此不要在多处注册同一平台。
func registerAdapter(platform string, factory AdapterFactory) {
	adapterBuilders[platform] = factory
}

// builtinAdapters 是宿主默认使用的构造器。
//
// 未实现的平台返回明确错误而不是 nil：宿主监督循环会把错误记进日志并
// 退避重试，用户能看到「telegram 适配器构建失败：尚未实现」，
// 而不是看到「运行中但永远不回话」。
func builtinAdapters(spec AdapterSpec) (Adapter, error) {
	// 测试覆盖优先，其次内置实现。
	if f, ok := adapterBuilders[spec.Platform]; ok && f != nil {
		return f(spec)
	}
	if f, ok := builtinFactories[spec.Platform]; ok && f != nil {
		return f(spec)
	}
	return nil, fmt.Errorf("im: 平台 %q 的适配器尚未实现", spec.Platform)
}
