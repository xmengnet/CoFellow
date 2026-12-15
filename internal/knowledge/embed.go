package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
)

// Embedder 把文本转成向量。实现方可以是 OpenAI 兼容 /v1/embeddings、Ollama，
// 或测试用的确定性桩。
//
// ModelID 必须能唯一标识「模型 + 维度 + 归一化方式」：
// 换模型后旧向量不再参与检索，因此知识库会记录它并与当前配置比对。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	ModelID() string
	Dims() int
}

// EmbeddingConfig 是一次嵌入调用的连接参数，来自用户选中的模型供应商。
type EmbeddingConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	// Dims 是期望维度；0 表示未知，由服务端返回结果推断。
	Dims int
	// BatchSize 单次请求的文本数上限，0 用默认值。
	BatchSize int
}

// Vector 是一条分块的向量。以 little-endian float32 的 BLOB 存储。
type Vector struct {
	ChunkID string
	Values  []float32
}

// EncodeVector 把 float32 切片编码成 little-endian BLOB。
func EncodeVector(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		bits := math.Float32bits(f)
		buf[i*4] = byte(bits)
		buf[i*4+1] = byte(bits >> 8)
		buf[i*4+2] = byte(bits >> 16)
		buf[i*4+3] = byte(bits >> 24)
	}
	return buf
}

// DecodeVector 把 BLOB 还原成 float32 切片；长度不是 4 的倍数时返回错误。
func DecodeVector(buf []byte) ([]float32, error) {
	if len(buf)%4 != 0 {
		return nil, fmt.Errorf("vector blob length %d is not a multiple of 4", len(buf))
	}
	out := make([]float32, len(buf)/4)
	for i := range out {
		bits := uint32(buf[i*4]) | uint32(buf[i*4+1])<<8 |
			uint32(buf[i*4+2])<<16 | uint32(buf[i*4+3])<<24
		out[i] = math.Float32frombits(bits)
	}
	return out, nil
}

// CosineSimilarity 计算余弦相似度。零向量与维度不一致都返回 0，
// 避免产生 NaN 污染排序（NaN 在 sort 里会让顺序不可预测）。
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// dotFromBlob 直接在存储的 little-endian float32 BLOB 上计算与查询向量的点积。
//
// 写入端（embedItem）与查询端（searchHybrid）都调用了 normalizeVector，
// 两个单位向量的点积就是余弦相似度，不必再解码成切片、也不必重复算两遍范数。
// 直接在 BLOB 上读可以省掉检索热路径上每行一次 []float32 分配。
// BLOB 长度不是 4 的倍数或与 query 维度不符时返回 0，与 CosineSimilarity 的
// 防御口径一致（零向量同样得 0，由调用方按「不可用候选」过滤）。
func dotFromBlob(query []float32, blob []byte) float64 {
	if len(query) == 0 || len(blob) != len(query)*4 {
		return 0
	}
	var dot float64
	for i, q := range query {
		bits := binary.LittleEndian.Uint32(blob[i*4:])
		dot += float64(q) * float64(math.Float32frombits(bits))
	}
	return dot
}

// textHash 是嵌入去重键：同一段文本只调用一次嵌入服务。
// 前置模型 ID 前缀由调用方拼接，这里只保证内容哈希稳定。
func textHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// normalizeVector 把向量缩放为单位长度。部分兼容实现返回未归一化向量，
// 存入前统一归一化可以让查询侧只做点积（等价于余弦），也便于检查维度。
// 零向量原样返回，由调用方按「无效向量」拒绝。
func normalizeVector(v []float32) []float32 {
	var norm float64
	for _, f := range v {
		norm += float64(f) * float64(f)
	}
	if norm == 0 {
		return v
	}
	norm = math.Sqrt(norm)
	out := make([]float32, len(v))
	for i, f := range v {
		out[i] = float32(float64(f) / norm)
	}
	return out
}
