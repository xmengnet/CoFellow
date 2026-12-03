---
name: git-clean-branches
description: 当用户想清理分支、删除已合并分支、找出长期未更新的 stale 分支，或问「哪些分支可以删」时使用。默认只读预览，列出候选并说明依据，用户确认后才删除。
---

# 清理分支

目标：找出可以安全删除的分支，先报告，再执行。**默认 dry-run**，不要一上来就删。

## 1. 收集事实

```bash
git fetch --all --prune
git branch -vv
git branch --merged <base>
git for-each-ref --sort=committerdate --format='%(refname:short) %(committerdate:iso8601)' refs/heads
```

- 基准分支优先用用户指定的；否则取 `origin/HEAD` 指向的分支，再回落到 `main` / `master`。
- 当前分支永远不删。
- 保护分支：读取 `git config --get-all branch.cleanup.protected`，并默认保护 `main`、`master`、`develop`、`release/*`。

## 2. 分类候选

分别列出：

- **已合并**：`git branch --merged <base>` 中、不在保护名单、不是当前分支的本地分支。
- **过期**：用户给了天数时，最后提交早于该天数的分支；没给就不要自行判断「过期」。
- **远程**：只有用户明确要清理远程时才列 `git branch -r --merged <base>`。

每条给出最后提交时间与合并依据，让用户能判断。

## 3. 确认后执行

用户确认具体分支后：

```bash
git branch -d <branch>          # 已合并，安全删除
git push origin --delete <branch>  # 仅当用户明确要求清理远程
```

- 未合并分支不要用 `-D`，除非用户明确点名并知道后果。
- 一次删除多个分支前，再列一遍最终清单。
- 删除失败（未合并、被 worktree 占用）时如实报告原因，不要绕过。
