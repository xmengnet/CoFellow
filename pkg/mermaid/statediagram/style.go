package statediagram

import "strings"

// applyStyles merges comma separated `key:value` declarations onto dst.
func applyStyles(dst map[string]string, styles []string) {
	for _, decl := range styles {
		for _, part := range strings.Split(decl, ",") {
			part = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(part), ";"))
			if part == "" {
				continue
			}
			key, value, ok := strings.Cut(part, ":")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			value = strings.TrimSpace(strings.TrimSuffix(value, ";"))
			if key == "" {
				continue
			}
			dst[key] = value
		}
	}
}
