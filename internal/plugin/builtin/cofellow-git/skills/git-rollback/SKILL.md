---
name: git-rollback
description: 当用户想把分支回退到某个提交/tag、撤销错误提交、恢复误删改动，或问「怎么回到之前那个版本」时使用。默认优先 revert；reset 必须说明影响并得到明确确认，执行前先建备份分支。
---

# 回滚版本

目标：安全地回到历史版本。**默认用 revert**，它保留历史、不影响协作者；reset 只在用户明确要求时使用。

## 1. 先确认现状

```bash
git fetch --all --prune
git status --porcelain
git log --oneline -n 20
git tag --merged
```

- 工作区有未提交改动时先处理，不要让 `reset --hard` 静默丢掉它们。
- 确认当前分支、目标版本（commit hash / tag / reflog 引用）和回滚范围。
- 目标不明确时列出最近 20 条提交让用户选，不要猜。

## 2. 选择模式

**revert（默认，安全）**：生成反向提交，历史完整，可直接普通推送。

```bash
git revert --no-edit <target>..HEAD
```

**reset（危险，改写历史）**：仅当用户明确说「回退/重置到某提交」并理解需要强推时使用。

```bash
git switch <branch>
git branch backup/<branch>-<timestamp>   # 先留退路
git reset --hard <target>
```

- reset 前必须建备份分支，并告诉用户如何恢复。
- 不执行 `git push --force`；需要强推时提示用户手动用 `--force-with-lease`，并说明会影响其他协作者。
- 受保护分支（main/master/production）上做 reset 时，要求额外确认。

## 3. 收尾

- 报告回滚后的 `git log --oneline -n 5` 与 `git status`。
- 说明这次回滚**改变了什么、没改变什么**。
- 建议并征得同意后运行项目自己的构建/测试命令，确认回滚后仍可用。
- 不自动推送；推送是用户的决定。
