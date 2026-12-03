---
name: git-commit
description: 当用户要求提交代码、生成 commit message、整理暂存区、拆分提交，或问「这些改动该怎么提交」时使用。只读 Git 事实，按 Conventional Commits 生成信息；默认先给草稿，用户确认后才真正提交。
---

# 提交代码

目标：把工作区里的改动整理成**原子、可回溯**的提交。只使用 Git，不调用包管理器或构建工具。

## 1. 先看事实

```bash
git rev-parse --is-inside-work-tree
git status --porcelain
git diff --stat
git diff --cached --stat
```

- 不在仓库里、处于 rebase/merge 冲突、或 detached HEAD：先说明状态，处理完再提交。
- 暂存区为空而工作区有改动：不要擅自 `git add -A`。先给出分组建议，让用户选择。
- 检查改动里是否有 `.env`、凭证、密钥文件；发现就明确提醒，不要把这些文件纳入提交。

## 2. 判断要不要拆分

出现以下任一情况时，先给拆分方案而不是直接提交：

- 改动涉及互不相关的关注点（功能 + 文档 + 格式）。
- 同时包含 `feat` / `fix` / `refactor` 等不同类型。
- diff 超过约 300 行，或跨多个顶级目录。

拆分时给出每一组的 pathspec，例如：

```text
1. feat(core): 引入 turn 状态机校验 —— src/core/machine/**
2. test(core): 覆盖非法状态迁移 —— src/core/machine/*_test.go
3. docs: 更新内核说明 —— docs/kernel/**
```

## 3. 生成提交信息

格式：`<type>(<scope>): <subject>`，首行不超过 72 字符，祈使语气。

- `type`：`feat` `fix` `docs` `refactor` `test` `chore` `perf` `style` `ci` `revert`。
- `scope`：受影响的模块，如 `ui` `core` `plugin` `docs`。
- 正文写清三件事：**为什么改**、**怎么实现**、**怎么验证**。项目 `AGENTS.md` 有更严格要求时以它为准。
- 破坏性变更单独写 `BREAKING CHANGE:` 段落。
- 用户要求 emoji 时才加，不要默认加。

## 4. 提交前确认

先把完整草稿给用户看。只有用户明确说「提交」后才执行：

```bash
git add <paths>
git commit -F .git/COMMIT_EDITMSG
```

- 默认运行本地钩子；只有用户明确要求时才加 `--no-verify`。
- 不要顺手 `git push`，也不要改写已有提交历史，除非用户明确要求。
- 用户只想要信息时，停在草稿，不要执行 `git add` / `git commit`。
