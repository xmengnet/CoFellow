package classdiagram

import (
	"regexp"
	"strings"
)

// methodRe is ClassMember.parseMember's method regular expression,
// /([#+~-])?(.+)\((.*)\)([\s$*])?(.*)([$*])?/. Go's regexp package uses the
// same leftmost-first, greedy semantics as JavaScript, so the capture groups
// line up with upstream.
var methodRe = regexp.MustCompile(`^([#+~-])?(.+)\((.*)\)([\s$*])?(.*)([$*])?$`)

// parseMember builds a Member from one member line. memberType "method" is
// used when the line contains `(...)`, "attribute" otherwise; addMember in
// classDb.ts makes the same choice by looking for `)`.
func parseMember(input string, method bool) Member {
	m := Member{Method: method}
	if method {
		match := methodRe.FindStringSubmatch(input)
		if match != nil {
			detected := strings.TrimSpace(match[1])
			m.Visibility = normalizeVisibility(detected)
			m.Name = match[2]
			m.Parameters = strings.TrimSpace(match[3])
			classifier := strings.TrimSpace(match[4])
			m.ReturnType = strings.TrimSpace(match[5])
			if classifier == "" {
				if rt := m.ReturnType; rt != "" {
					last := rt[len(rt)-1]
					if last == '$' || last == '*' {
						classifier = string(last)
						m.ReturnType = rt[:len(rt)-1]
					}
				}
			}
			m.Classifier = classifier
		} else {
			// A malformed method line keeps the raw text so nothing is lost.
			m.Name = strings.TrimSpace(input)
		}
	} else {
		length := len(input)
		if length > 0 {
			first := input[:1]
			last := input[length-1:]
			if visibilityValues[Visibility(first)] {
				m.Visibility = Visibility(first)
			}
			classifier := ""
			if last == "$" || last == "*" {
				classifier = last
			}
			start := 0
			if m.Visibility != "" {
				start = 1
			}
			end := length
			if classifier != "" {
				end = length - 1
			}
			if start > end {
				start = end
			}
			m.Name = input[start:end]
			m.Classifier = classifier
		}
	}
	// Preserve one leading space only, like ClassMember.parseMember.
	m.Name = strings.TrimSpace(m.Name)
	m.Classifier = strings.TrimSpace(m.Classifier)
	m.Parameters = strings.TrimSpace(m.Parameters)
	m.ReturnType = strings.TrimSpace(m.ReturnType)
	return m
}

// visibilityValues mirrors classTypes.ts visibilityValues.
var visibilityValues = map[Visibility]bool{
	VisibilityProtected: true,
	VisibilityPublic:    true,
	VisibilityPackage:   true,
	VisibilityPrivate:   true,
	VisibilityNone:      true,
}

func normalizeVisibility(s string) Visibility {
	v := Visibility(s)
	if visibilityValues[v] {
		return v
	}
	return VisibilityNone
}

// memberFromLine turns one line of a class body into a Member or annotation.
// It reports ok=false for blank lines.
func memberFromLine(line string) (member Member, annotation string, ok bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return Member{}, "", false
	}
	if strings.HasPrefix(s, "<<") && strings.HasSuffix(s, ">>") && len(s) > 4 {
		return Member{}, strings.TrimSpace(s[2 : len(s)-2]), true
	}
	if strings.Contains(s, "(") {
		return parseMember(s, true), "", true
	}
	return parseMember(s, false), "", true
}
