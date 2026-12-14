package classdiagram

import "strings"

// ParseGenericTypes turns Mermaid's `~T~` generics into `&lt;T&gt;` safe
// text, porting diagrams/common/common.ts parseGenericTypes (and its
// processSet/shouldCombineSets helpers) line by line.
//
//	ParseGenericTypes("List~int~")      // "List<int>"
//	ParseGenericTypes("Map~K, V~")      // "Map<K, V>"
func ParseGenericTypes(input string) string {
	sets := splitKeepSeparator(input, ',')
	var b strings.Builder
	for i := 0; i < len(sets); i++ {
		set := sets[i]
		if set == "," && i > 0 && i+1 < len(sets) {
			prev, next := sets[i-1], sets[i+1]
			if countOccurrence(prev, "~") == 1 && countOccurrence(next, "~") == 1 {
				set = prev + "," + next
				i++
				s := b.String()
				if idx := strings.LastIndex(s, prev); idx >= 0 {
					b.Reset()
					b.WriteString(s[:idx])
				}
			}
		}
		b.WriteString(processSet(set))
	}
	return b.String()
}

func countOccurrence(s, sub string) int {
	if sub == "" {
		return 0
	}
	n := strings.Count(s, sub)
	if n < 0 {
		return 0
	}
	return n
}

func processSet(input string) string {
	if countOccurrence(input, "~") <= 1 {
		return input
	}
	hasStartingTilde := false
	if countOccurrence(input, "~")%2 != 0 && strings.HasPrefix(input, "~") {
		input = input[1:]
		hasStartingTilde = true
	}
	chars := []rune(input)
	first := indexRune(chars, '~')
	last := lastIndexRune(chars, '~')
	for first != -1 && last != -1 && first != last {
		chars[first] = '<'
		chars[last] = '>'
		first = indexRune(chars, '~')
		last = lastIndexRune(chars, '~')
	}
	out := string(chars)
	if hasStartingTilde {
		out = "~" + out
	}
	return out
}

func indexRune(rs []rune, r rune) int {
	for i, c := range rs {
		if c == r {
			return i
		}
	}
	return -1
}

func lastIndexRune(rs []rune, r rune) int {
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i] == r {
			return i
		}
	}
	return -1
}

// splitKeepSeparator splits s on sep, keeping sep as its own element, like
// String.prototype.split(/(,)/).
func splitKeepSeparator(s string, sep rune) []string {
	var out []string
	start := 0
	for i, r := range s {
		if r == sep {
			if i > start {
				out = append(out, s[start:i])
			}
			out = append(out, string(sep))
			start = i + len(string(sep))
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func trimSpace(s string) string { return strings.TrimSpace(s) }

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
