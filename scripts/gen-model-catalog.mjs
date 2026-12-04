#!/usr/bin/env node
// 从 models.dev v2 生成 CoFellow 内嵌的模型能力目录快照。
//
// 用法：
//   node scripts/gen-model-catalog.mjs                       # 联网拉取官方快照
//   node scripts/gen-model-catalog.mjs --input <path>         # 用本地文件（离线/调试）
//   node scripts/gen-model-catalog.mjs --out <path>           # 自定义输出（默认 pkg/modelcatalog/catalog.json.gz）
//
// 为什么是构建期生成、产物入库：
//   - 单二进制、零 CGO、离线可用，运行时不能依赖网络；
//   - 快照版本随代码一起评审，档位结论的变化能在 diff 里看见；
//   - models.dev v2 的 schema 标 experimental，生成失败的爆炸半径应当止于
//     「这份提交没更新」，而不是「用户升级后模型全都失去档位」。
//
// 为什么只留我门用到的字段：v2 全量 13MB，精简后 1.5MB / gzip 134KB。
// 保留字段与 docs/config/model-catalog-spec.md §3.3 一一对应，改这里必须同步文档。

import { createReadStream, existsSync } from "node:fs";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const SOURCE_URL = "https://models.dev/experimental/v2.0/api.json";
const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const defaultOut = resolve(repoRoot, "pkg/modelcatalog/catalog.json.gz");

// 只收 chat 类型：图像、语音、embedding 等条目的能力字段语义不同，
// 混进来只会让“按 id 查找”命中到不该命中的记录。
const KEPT_TYPE = "chat";

function parseArgs(argv) {
	const out = { input: "", out: defaultOut, timeout: 30_000 };
	for (let i = 0; i < argv.length; i++) {
		const arg = argv[i];
		if (arg === "--input") out.input = resolve(argv[++i] ?? "");
		else if (arg === "--out") out.out = resolve(argv[++i] ?? defaultOut);
		else if (arg === "--timeout") out.timeout = Number(argv[++i] ?? 30_000);
		else if (arg === "--help" || arg === "-h") {
			console.log(`用法: node scripts/gen-model-catalog.mjs [--input <path>] [--out <path>] [--timeout <ms>]`);
			process.exit(0);
		} else {
			throw new Error(`未知参数: ${arg}`);
		}
	}
	return out;
}

async function loadSource(input, timeout) {
	if (input) {
		if (!existsSync(input)) throw new Error(`--input 指向的文件不存在: ${input}`);
		return JSON.parse(await readFile(input, "utf8"));
	}
	const controller = new AbortController();
	const timer = setTimeout(() => controller.abort(), timeout);
	try {
		const resp = await fetch(SOURCE_URL, { signal: controller.signal });
		if (!resp.ok) throw new Error(`拉取 ${SOURCE_URL} 失败: HTTP ${resp.status}`);
		return await resp.json();
	} finally {
		clearTimeout(timer);
	}
}

// reasoning 只保留「能不能思考」和「怎么调强度」两类事实：
//   - 缺省 = 不可思考；
//   - {toggle: true} = 只能开关；
//   - {effort: [...] } = 可调档（toggle 与 effort 并存时两者都记）；
//   - {budget: {min,max}} = 仅有 token 预算（Anthropic 旧模型、Qwen）。
// 空数组 effort 与缺省必须区分：`reasoning_options: []` 表示「模型会思考但不可控」，
// 与「压根不会思考」是两件事，前端显示完全不同。
function compactReasoning(capabilities) {
	const reasoning = capabilities?.reasoning;
	if (!reasoning) return undefined;
	// v2 用 supported 标记；个别条目只给 effort 数组而没有 supported，
	// 这种情况同样按「可思考」处理，否则会丢掉已经明确列出的档位。
	if (reasoning.supported !== true && !Array.isArray(reasoning.effort)) return undefined;
	const out = {};
	if (reasoning.toggle === true) out.toggle = true;
	if (Array.isArray(reasoning.effort)) {
		const values = reasoning.effort.filter((v) => typeof v === "string" && v.trim() !== "");
		if (values.length > 0) out.effort = values;
		// 显式空数组：标记为「可思考但无档位可选」，区别于缺省。
		else if (reasoning.effort.length === 0) out.uncontrolled = true;
	}
	if (reasoning.budget && typeof reasoning.budget === "object") {
		const budget = {};
		if (Number.isFinite(reasoning.budget.min)) budget.min = reasoning.budget.min;
		if (Number.isFinite(reasoning.budget.max)) budget.max = reasoning.budget.max;
		if (Object.keys(budget).length > 0) out.budget = budget;
	}
	if (Object.keys(out).length === 0) out.uncontrolled = true;
	return out;
}

function compactModel(model) {
	const caps = model?.capabilities ?? {};
	const limits = model?.limit ?? {};
	const modalities = model?.modalities ?? {};
	const input = Array.isArray(modalities.input) ? modalities.input : [];
	const output = Array.isArray(modalities.output) ? modalities.output : [];
	const hasImage = (list) =>
		list.some((m) => typeof m === "string" && (m === "image" || m.startsWith("image/")));

	const entry = {
		name: typeof model?.name === "string" && model.name ? model.name : undefined,
		context: Number.isFinite(limits.context) && limits.context > 0 ? limits.context : undefined,
		output: Number.isFinite(limits.output) && limits.output > 0 ? limits.output : undefined,
		// image 是输入模态（能看图），imageOutput 是输出模态（能出图）。
		// 两者独立，不能互相推导：许多视觉模型只能看图，图片模型只写不读。
		image: hasImage(input),
		imageOutput: hasImage(output),
		tools: caps.tools?.supported === true,
	};

	const reasoning = compactReasoning(caps);
	if (reasoning) entry.reasoning = reasoning;
	if (typeof model?.canonical_model_id === "string" && model.canonical_model_id) {
		entry.canonical = model.canonical_model_id;
	}
	if (typeof model?.status === "string" && model.status) entry.status = model.status;

	// 去掉值为 undefined / false 的键：快照是提交进仓库的产物，体积与可读性都要紧。
	const cleaned = {};
	for (const [k, v] of Object.entries(entry)) {
		if (v === undefined) continue;
		if (v === false) continue;
		cleaned[k] = v;
	}
	return cleaned;
}

function buildSnapshot(source) {
	const providers = {};
	let modelCount = 0;
	let reasoningCount = 0;

	for (const [providerID, provider] of Object.entries(source ?? {})) {
		const models = provider?.models;
		if (!models || typeof models !== "object") continue;

		const kept = {};
		for (const [modelID, model] of Object.entries(models)) {
			// v2 一定会写 type；缺省时按 chat 处理（老版本 v1 迁移过来的条目）。
			const type = model?.type;
			if (type !== undefined && type !== KEPT_TYPE) continue;
			if (!modelID) continue;
			const compact = compactModel(model);
			if (compact.reasoning) reasoningCount++;
			kept[modelID] = compact;
			modelCount++;
		}
		if (Object.keys(kept).length === 0) continue;

		providers[providerID] = {
			name: typeof provider?.name === "string" && provider.name ? provider.name : providerID,
			models: kept,
		};
	}

	const snapshot = {
		generatedAt: new Date().toISOString().slice(0, 10),
		generatedBy: "scripts/gen-model-catalog.mjs",
		source: SOURCE_URL,
		providers,
	};
	return { snapshot, modelCount, reasoningCount };
}

async function main() {
	const args = parseArgs(process.argv.slice(2));
	const source = await loadSource(args.input, args.timeout);
	const built = buildSnapshot(source);
	const { snapshot, modelCount, reasoningCount } = built;

	const json = JSON.stringify(snapshot);
	const gz = gzipSync(Buffer.from(json, "utf8"), { level: 9 });

	await mkdir(dirname(args.out), { recursive: true });
	await writeFile(args.out, gz);

	const providerCount = Object.keys(snapshot.providers).length;
	console.log(
		[
			`供应商 ${providerCount} 个 / 模型 ${modelCount} 个（含思考信息 ${reasoningCount} 个）`,
			`原始 ${(json.length / 1024 / 1024).toFixed(2)} MB → gzip ${(gz.length / 1024).toFixed(0)} KB`,
			`输出 ${args.out}`,
		].join("\n"),
	);
}

// 未捕获的异常必须让进程以非零码退出：make 目标据此判断快照是否需要重生成。
main().catch((err) => {
	console.error(`生成模型目录失败: ${err?.message ?? err}`);
	process.exit(1);
});
