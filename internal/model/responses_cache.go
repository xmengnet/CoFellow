package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// 本文件实现 OpenAI Responses 协议的 prompt_cache_key。
//
// 背景：Responses API 会按「前缀」自动缓存，但命中率取决于服务端能否
// 把两次请求归到同一条缓存线上。官方推荐的 prompt_cache_key 就是这个线索：
// 前缀相同、key 相同的请求会被优先复用同一条缓存。
//
// 不按会话 ID 派生，而是按「缓存前缀本身的指纹」派生：
//   - 缓存的对象是 system + tools 这段前缀，前缀变了就不可能命中，
//     此时换 key 反而是正确行为（避免污染旧缓存线）；
//   - 同一段前缀在不同会话里也会命中，用会话 ID 反而浪费。
//
// 为什么用 sha256 而不是把整段前缀塞进 key：官方要求 key 是短字符串，
// 且不宜包含用户内容（会被写入服务端日志）。哈希只泄露「是否同一前缀」。

// promptCacheKeyPrefix 是所有 key 的固定前缀，便于在服务端日志里辨认来源。
const promptCacheKeyPrefix = "cofellow-"

// responsesPromptCacheKey 返回本次请求的缓存键。
//
// 入参是已经构造好的 system 文本与工具定义顺序：调用方直接传实际发出去的
// 内容，避免「key 按 A 算、请求发的是 B」这类只在特定路径出现的错配。
//
// 返回空串表示无法派生（没有 system 也没有 tools）：此时不发该字段，
// 让服务端按默认行为处理。
func responsesPromptCacheKey(systemText string, toolNames []string) string {
	systemText = strings.TrimSpace(systemText)
	if systemText == "" && len(toolNames) == 0 {
		return ""
	}

	// 用换行分隔而不是直接拼接：`["ab","c"]` 与 `["a","bc"]` 直接拼会得到
	// 相同输入，哈希相同但工具集不同——缓存键必须能区分它们。
	h := sha256.New()
	h.Write([]byte("system\x00"))
	h.Write([]byte(systemText))
	for _, name := range toolNames {
		h.Write([]byte("\x00tool\x00"))
		h.Write([]byte(name))
	}
	sum := h.Sum(nil)
	// 取前 8 字节（16 个十六进制字符）足够区分缓存线：
	// 碰撞概率与「同前缀误判」的代价相比可以忽略，且 key 更短。
	return promptCacheKeyPrefix + hex.EncodeToString(sum[:8])
}
