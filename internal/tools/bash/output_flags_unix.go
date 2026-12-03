//go:build !windows

package bash

import "syscall"

// outputNoFollowFlag 拒绝跟随符号链接：canonical output 目录在用户目录下，
// 若被替换成指向任意文件的链接，追加写会污染目标文件（原版 ZCode 同样
// 使用 O_NOFOLLOW）。O_CREAT 打开已存在的普通文件不受影响。
const outputNoFollowFlag = syscall.O_NOFOLLOW
