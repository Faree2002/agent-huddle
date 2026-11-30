// Package sanitize holds the provider-independent data-minimisation helpers used by every
// adapter: secret redaction, truncation and dropping of content fields. No I/O, no models.
package sanitize

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// ContentKeys are field names that carry file contents or edit text in known providers.
var ContentKeys = map[string]bool{
	"content": true, "old_string": true, "new_string": true, "new_source": true,
	"old_str": true, "new_str": true, "file_text": true, "patch": true, "diff": true,
}

// DropContent replaces string values of ContentKeys (at any depth ≤ 4) by "<key>_len".
func DropContent(m map[string]any, depth int) {
	if depth > 4 {
		return
	}
	for k, v := range m {
		if ContentKeys[k] {
			if s, ok := v.(string); ok {
				delete(m, k)
				m[k+"_len"] = len(s)
				continue
			}
		}
		switch t := v.(type) {
		case map[string]any:
			DropContent(t, depth+1)
		case []any:
			for _, e := range t {
				if mm, ok := e.(map[string]any); ok {
					DropContent(mm, depth+1)
				}
			}
		}
	}
}

// AllowlistScalars keeps only the allowed scalar fields of v (strings cut to 200 bytes) and
// marks the result as slimmed. Everything else (outputs, file contents, results) is dropped.
func AllowlistScalars(v any, allowed map[string]bool) any {
	out := map[string]any{"_slim": true}
	if t, ok := v.(map[string]any); ok {
		for k, val := range t {
			if !allowed[k] {
				continue
			}
			switch x := val.(type) {
			case bool, float64:
				out[k] = x
			case string:
				out[k] = Trunc(x, 200)
			}
		}
	}
	return out
}

// CutStrings redacts and truncates every string in m (depth ≤ 4).
func CutStrings(m map[string]any, max, depth int) {
	if depth > 4 {
		return
	}
	for k, v := range m {
		switch t := v.(type) {
		case string:
			m[k] = Clean(t, max)
		case map[string]any:
			CutStrings(t, max, depth+1)
		case []any:
			for i, e := range t {
				if s, ok := e.(string); ok {
					t[i] = Clean(s, max)
				} else if mm, ok := e.(map[string]any); ok {
					CutStrings(mm, max, depth+1)
				}
			}
		}
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{10,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-~+/]{16,}=*`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`), // JWT
	regexp.MustCompile(`\bsk_live_[A-Za-z0-9]{16,}`),                                         // Stripe
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{20,}`),                                        // GitLab
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`),                                             // npm (not $npm_package_*)
	regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`),                                              // Hugging Face
	regexp.MustCompile(`\bya29\.[A-Za-z0-9_\-]{20,}`),                                        // Google OAuth access token
}

// prefixed secrets: the first group is kept, the second is masked.
var prefixedSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(\bauthorization:\s*basic\s+)([A-Za-z0-9+/]{8,}=*)`),
	regexp.MustCompile(`(\bcurl\b[^\n|;&]*?\s(?:-u|--user)(?:\s+|=))("[^"]*"|'[^']*'|[^\s"']+)`),
	// mysql -pSECRET (attached only: "-p dbname" is a database name, "-P" is the port).
	regexp.MustCompile(`(\bmysql(?:dump|admin|sh)?\b[^\n|;&]*?\s-p)("[^"]*"|'[^']*'|[^\s"']+)`),
}

var kvSecret = regexp.MustCompile(`(?i)\b([A-Za-z0-9_\-]*(password|passwd|pwd|secret|token|api[_\-]?key|apikey|access[_\-]?key|account[_\-]?key)[A-Za-z0-9_\-]*)("?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s"'&;|,]+)`)
var flagSecret = regexp.MustCompile(`(?i)(\s--?[a-z\-]*(password|passwd|secret|token|api-?key)[a-z\-]*)(\s+)("[^"]*"|'[^']*'|[^\s"'&;|]+)`)
var urlCreds = regexp.MustCompile(`(?i)([a-z][a-z0-9+.\-]*://)([^/\s:@]+):([^/\s@]+)@`)

// Redact masks things that look like credentials.
func Redact(s string) string {
	if s == "" {
		return s
	}
	for _, re := range secretPatterns {
		s = re.ReplaceAllString(s, "«redactado»")
	}
	for _, re := range prefixedSecrets {
		s = re.ReplaceAllString(s, "$1«redactado»")
	}
	s = urlCreds.ReplaceAllString(s, "$1$2:«redactado»@")
	s = flagSecret.ReplaceAllString(s, "$1$3«redactado»")
	s = kvSecret.ReplaceAllStringFunc(s, func(m string) string {
		sub := kvSecret.FindStringSubmatch(m)
		if len(sub) < 5 || strings.Contains(sub[4], "«redactado»") {
			return m
		}
		return sub[1] + sub[3] + "«redactado»"
	})
	return s
}

// redactMargin: text is cut to max+redactMargin BEFORE redaction (regexes over megabytes are
// slow and would delay the hook), then cut to max. A secret straddling the max boundary is still
// seen whole inside the margin, so it is redacted rather than left half-visible.
const redactMargin = 512

// Clean redacts and truncates.
func Clean(s string, max int) string { return Trunc(Redact(Trunc(s, max+redactMargin)), max) }

// Trunc cuts at a rune boundary.
func Trunc(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// Str returns m[k] when it is a string.
func Str(m map[string]any, k string) string { return str(m, k) }

// FirstNonEmpty returns the first non-empty string.
func FirstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// Between returns the trimmed text between markers a and b.
func Between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[:j])
}
