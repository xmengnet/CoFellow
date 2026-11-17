package plugin

import (
	"strconv"
	"strings"
)

// CompareVersions 比较两个版本号，返回 -1（a < b）、0（相等或不可比较）、1（a > b）。
//
// 规则：
//   - 去掉前导 v/V 与构建元数据（+xxx），按 `.` 分段做数字比较，缺失段视为 0；
//   - 主版本相同时，有预发布后缀（1.0.0-beta）小于无后缀（1.0.0），
//     预发布之间按字符串比较；
//   - 任一侧不是纯数字点分版本时返回 0，避免把 "latest"、空版本误判成可更新。
func CompareVersions(a, b string) int {
	aMain, aPre := splitVersion(a)
	bMain, bPre := splitVersion(b)

	aNums, aOK := numericSegments(aMain)
	bNums, bOK := numericSegments(bMain)
	if !aOK || !bOK {
		return 0
	}

	for i := 0; i < len(aNums) || i < len(bNums); i++ {
		av, bv := 0, 0
		if i < len(aNums) {
			av = aNums[i]
		}
		if i < len(bNums) {
			bv = bNums[i]
		}
		switch {
		case av < bv:
			return -1
		case av > bv:
			return 1
		}
	}

	switch {
	case aPre == bPre:
		return 0
	case aPre == "":
		return 1
	case bPre == "":
		return -1
	case aPre < bPre:
		return -1
	default:
		return 1
	}
}

// splitVersion 拆分主版本与预发布后缀。
func splitVersion(raw string) (main, pre string) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "v")
	raw = strings.TrimPrefix(raw, "V")
	if idx := strings.IndexByte(raw, '+'); idx >= 0 {
		raw = raw[:idx]
	}
	if idx := strings.IndexByte(raw, '-'); idx >= 0 {
		return raw[:idx], raw[idx+1:]
	}
	return raw, ""
}

// numericSegments 把点分版本解析成数字段；出现非数字段时返回 false。
func numericSegments(main string) ([]int, bool) {
	if strings.TrimSpace(main) == "" {
		return nil, false
	}

	parts := strings.Split(main, ".")
	nums := make([]int, len(parts))
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		nums[i] = n
	}
	return nums, true
}
