// Package sqliteutil 集中 SQLite 连接串与 WAL 维护策略。
//
// 为什么单独一包：会话、项目、自动化、UI 偏好四处各自拼 DSN，参数一旦
// 不一致就会埋下难以察觉的差异（例如只有一处开了 autocheckpoint）。
// 更重要的是 WAL 膨胀问题必须统一治理，见 DSN 的注释。
package sqliteutil

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
)

// autocheckpointPages 是 WAL 自动 checkpoint 的页数阈值（约 4MB）。
//
// 为什么必须显式设置：SQLite 默认值 1000 页看似够用，但**只要有一个读事务
// 长期不结束，checkpoint 就无法推进**，WAL 会一路膨胀。2026-11-27 实测
// db.sqlite-wal 涨到 3.6GB（主库仅 10MB），进程退出/关窗时刷盘把 UI 线程
// 卡在 wait_dev_flush（不可中断 I/O），表现为「点关闭按钮整个软件卡死」。
// 显式设一个较小的阈值 + Checkpoint 兜底，把最坏情况压到可控范围。
const autocheckpointPages = 256

// DSN 返回带统一 pragma 的 SQLite 连接串。
//
// 参数含义：
//   - busy_timeout：写锁竞争时最多等 5 秒，而不是立刻报 SQLITE_BUSY；
//   - journal_mode(WAL)：读写并发，避免 UI 与后台轮次互相阻塞；
//   - synchronous(NORMAL)：WAL 下的推荐档位，兼顾安全与写入速度；
//   - foreign_keys(ON)：级联删除依赖它，缺了会留下孤儿消息；
//   - wal_autocheckpoint：见 autocheckpointPages。
func DSN(dbPath string) string {
	// 必须把反斜杠也换掉：filepath.ToSlash 只在 Windows 上转换，交叉编译
	// 或测试里拿到 Windows 风格路径时会原样保留，DSN 就被截断在第一个 \ 处。
	// 这里按路径分隔符语义手工归一，任何平台都得到可解析的 URI。
	p := strings.ReplaceAll(filepath.ToSlash(dbPath), `\`, "/")
	return fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"+
			"&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"+
			"&_pragma=wal_autocheckpoint(%d)",
		p, autocheckpointPages,
	)
}

// Checkpoint 把 WAL 内容合并回主库并截断文件。
//
// 调用时机：应用退出前、以及长时间运行后的定期维护。RESTART 模式等待
// 当前读者结束后完成 checkpoint 并重开 WAL；拿不到锁时返回错误而不阻塞，
// 调用方可以选择忽略（下次启动会再试）。
func Checkpoint(db *sql.DB) error {
	if db == nil {
		return nil
	}
	// TRUNCATE 会把 WAL 截到 0 字节，是唯一能真正回收磁盘占用的模式。
	// PASSIVE/RESTART 只合并不回收文件大小，对「已经膨胀到几个 GB」的
	// 存量 WAL 无效。
	var busy, logFrames, checkpointed int
	err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed)
	if err != nil {
		return fmt.Errorf("wal_checkpoint: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("wal_checkpoint: 仍有 %d 个读者占用，未能截断 WAL", busy)
	}
	return nil
}
