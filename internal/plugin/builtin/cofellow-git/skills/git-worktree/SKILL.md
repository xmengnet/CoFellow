---
name: git-worktree
description: 当用户要新建 worktree、并行开发多个分支、列出/删除 worktree、迁移未提交改动，或问「怎么在不切分支的情况下开另一个任务」时使用。使用项目平级的 .cofellow/worktrees 目录，路径一律用绝对路径。
---

# 管理 Worktree

目标：让多个任务在不同目录并行工作，共享同一个 `.git`。所有操作先确认目标路径与分支。

## 1. 定位主仓库

```bash
git rev-parse --show-toplevel
git rev-parse --git-common-dir
```

当前目录已是 worktree 时，`--git-common-dir` 指向主仓库的 `.git`；用它的父目录作为主仓库根。始终用**绝对路径**，否则在 worktree 里再建 worktree 会出现 `../.cofellow/worktrees/.../...` 的嵌套。

默认布局（**手动创建**的 worktree）：

```text
<parent>/
├── <project>/                 # 主仓库
└── .cofellow/worktrees/
    └── <project>/
        ├── feature-a/
        └── hotfix-b/
```

用户指定了目录就听用户的。

> CoFellow 应用内通过「新建 worktree 会话」创建的 worktree 由应用管理在 `~/.cofellow/worktrees/<项目哈希>/`，不要手动改、删或迁移这些目录；需要操作时用应用自己的 worktree 管理入口。

## 2. 新建

```bash
git worktree add -b <branch> <abs-path> <base>
```

- 未指定分支时用目录名作为分支名；未指定 base 时用 `origin/HEAD` 或 `main`/`master`。
- 目录已存在、分支已被其它 worktree 占用时先报错，不要覆盖。
- 创建后按 `.gitignore` 复制环境文件（`.env`、`.env.*`），跳过 `.env.example` 之类模板；不要复制未在 `.gitignore` 中声明的文件。

## 3. 查看与清理

```bash
git worktree list
git worktree list --porcelain   # 脚本化解析用
git worktree prune              # 只清理失效引用
git worktree remove <abs-path>  # 删除工作目录
```

删除前必须检查该 worktree 是否有未提交改动：

```bash
git -C <abs-path> status --porcelain
```

有改动时先让用户决定提交、stash 还是迁移，不要直接 `--force`。

## 4. 迁移未提交改动

1. 确认源目录有未提交改动、目标目录干净。
2. 展示将要迁移的文件清单。
3. 用 `git diff` / `git stash` 生成补丁并在目标应用；冲突就停下来让用户处理。
4. 迁移完成后在两边各跑一次 `git status` 复核，并说明结果。

迁移只覆盖未提交改动；已提交内容用 `git cherry-pick`。
