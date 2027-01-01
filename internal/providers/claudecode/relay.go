package claudecode

import (
	"html"
	"regexp"
	"strings"
)

// In the Claude app, a session can hand work to another one. What the second one gets is not what the
// user wrote but an envelope of tags around it, and that would be the name of the session.

var (
	relayed  = regexp.MustCompile(`<relay from="|<wake reason="`)
	userSaid = regexp.MustCompile(`(?s)<(?:cited|message)\b[^>]*\b(?:author="user"|from="human")[^>]*>(.*?)(?:</(?:cited|message)>|$)`)
	noted    = regexp.MustCompile(`(?s)<note>(.*?)(?:</note>|$)`)
	anyTag   = regexp.MustCompile(`</?[a-z][\w-]*(?:\s[^>]*)?(?:>|$)`)
)

// request returns what was asked in a prompt: what the user wrote or, without it, what the other
// session did. Any other prompt is returned as it is.
func request(prompt string) string {
	if !relayed.MatchString(prompt) {
		return prompt
	}
	for _, re := range []*regexp.Regexp{userSaid, noted} {
		for _, m := range re.FindAllStringSubmatch(prompt, -1) {
			if s := untagged(m[1]); s != "" {
				return s
			}
		}
	}
	return untagged(prompt)
}

func untagged(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(anyTag.ReplaceAllString(s, " "))), " ")
}
