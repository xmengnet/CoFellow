#!/usr/bin/env node
// 检查 docs/ 与仓库根 markdown 之间的相对链接是否可达。
//
// 用途：文档重组（分类目录搬移）前后各跑一次，确认没有断链。
// 只检查相对路径链接；http(s)、mailto、纯锚点跳过。
//
// 用法：node scripts/check-doc-links.mjs [--verbose]
//
// 退出码：0 全部可达；1 存在断链。
import { readFileSync, existsSync } from 'node:fs'
import { readdir } from 'node:fs/promises'
import { dirname, join, resolve, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const verbose = process.argv.includes('--verbose')

/** 递归收集 markdown 文件。
 *
 * 跳过：依赖与产物目录、所有点目录（.git / .zcode 旧仓库备份 / .spec-workflow 等），
 * 以及本地专用的 docs/learn（被 .gitignore 忽略，不属于公开文档）。
 */
const SKIP_DIRS = new Set(['node_modules', 'vendor', 'build', 'dist', 'docs/learn'])

async function collectMarkdown(dir, out = []) {
  const entries = await readdir(dir, { withFileTypes: true })
  for (const entry of entries) {
    if (entry.name.startsWith('.') || SKIP_DIRS.has(entry.name)) continue
    const full = join(dir, entry.name)
    if (entry.isDirectory()) {
      const rel = relative(repoRoot, full).split('\\').join('/')
      if (SKIP_DIRS.has(rel)) continue
      await collectMarkdown(full, out)
    } else if (entry.isFile() && entry.name.endsWith('.md')) {
      out.push(full)
    }
  }
  return out
}

/** 抽出 markdown 里的相对链接目标（去掉锚点与标题）。
 *
 * 先剥离行内代码与围栏代码块：文档里有大量「格式示例」
 * （如 `- [标题](slug.md)`、`- [<title>](<url>)`），它们不是真链接。
 * 再用占位符过滤兜住漏网的尖括号写法。
 */
function extractLinks(rawContent) {
  const content = stripCode(rawContent)
  const links = []
  const re = /\[[^\]]*\]\(([^)]+)\)/g
  let m
  while ((m = re.exec(content)) !== null) {
    let target = m[1].trim()
    // 去掉可选的 title： [x](path "title")
    target = target.replace(/\s+"[^"]*"$/, '')
    if (!target) continue
    if (/^(https?:|mailto:|tel:|data:|#)/i.test(target)) continue
    // 占位符（<url>、{path}、your-file.md 之类）不是真链接
    if (/[<>{}]/.test(target)) continue
    links.push(target.split('#')[0])
  }
  return links.filter(Boolean)
}

/** 去掉围栏代码块与行内代码，避免把示例当成链接。 */
function stripCode(content) {
  return content
    .replace(/^```[\s\S]*?^```/gm, '')
    .replace(/`[^`\n]*`/g, '')
}

const files = await collectMarkdown(repoRoot)
const broken = []
let total = 0

for (const file of files) {
  const content = readFileSync(file, 'utf8')
  for (const target of extractLinks(content)) {
    total++
    // 以仓库根为基准解析（项目内文档统一用仓库相对路径解析更稳）
    const resolved = resolve(dirname(file), decodeURIComponent(target))
    if (!existsSync(resolved)) {
      broken.push({ file: relative(repoRoot, file), target })
    }
  }
}

if (verbose) {
  console.log(`检查 ${files.length} 个 markdown 文件，${total} 个相对链接。`)
}

if (broken.length === 0) {
  console.log(`✅ 文档链接全部可达（${files.length} 个文件 / ${total} 个链接）`)
  process.exit(0)
}

console.log(`❌ 发现 ${broken.length} 个断链（共 ${total} 个链接）：`)
const byFile = new Map()
for (const b of broken) {
  if (!byFile.has(b.file)) byFile.set(b.file, [])
  byFile.get(b.file).push(b.target)
}
for (const [file, targets] of byFile) {
  console.log(`  ${file}`)
  for (const t of targets) console.log(`    → ${t}`)
}
process.exit(1)
