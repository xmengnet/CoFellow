package tools

import (
	"path/filepath"
	"strings"
)

// WorkspaceAware 由需要绑定工作区根目录的工具实现。
//
// 背景：此前所有文件/检索工具都按「进程当前目录」解析模型给的相对路径，
// 项目切换（侧栏选另一个项目、恢复历史会话）只改了界面标签，实际读写仍落在
// 启动目录。这里给工具一个显式的根，Runtime 在切换工作区时统一重绑。
type WorkspaceAware interface {
	SetWorkspaceRoot(root string)
}

// WorkspaceCloner 由需要绑定工作区根目录的工具实现，用于产出**某工作区的独立副本**。
//
// 为什么需要克隆而不是只靠 SetWorkspaceRoot：多会话并行时，两个会话可能分属
// 不同工作区，而工具实例是共享的、根是可写字段——A 会话 SetWorkspaceRoot 之后，
// B 会话的读写就会落到 A 的目录。SetWorkspaceRoot 只保留给「确实只有单会话」
// 的路径（CLI、测试）；并行路径一律走 Registry.For(root) 拿快照。
//
// 约定：返回的副本与原实例不共享任何可变字段（浅拷贝够用，因为唯一的可变字段
// 就是根）。返回 nil 表示该工具不需要工作区绑定。
type WorkspaceCloner interface {
	CloneWithRoot(root string) any
}

// ResolvePath 把工具入参中的路径解析到工作区根下：
//   - 空路径原样返回空（由各工具自己决定默认值）；
//   - 绝对路径原样返回：模型显式给出绝对路径时尊重它的意图；
//   - 相对路径拼接到 root 下；root 为空时等价于"用进程当前目录"（历史行为）。
func ResolvePath(root, p string) string {
	p = strings.TrimSpace(p)
	if p == "" || filepath.IsAbs(p) || strings.TrimSpace(root) == "" {
		return p
	}
	return filepath.Join(root, p)
}
