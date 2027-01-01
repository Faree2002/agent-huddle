package main

import (
	"fmt"
	"net/url"
)

const repoURL = "https://github.com/Faree2002/agent-huddle"

// feedbackURL is the page where the user writes a report. It carries only the version and the
// system: never paths, project names, prompts or the token. Security problems go to GitHub's
// private report, not to a public issue. The parameters are the field ids of
// .github/ISSUE_TEMPLATE/bug.yml.
func feedbackURL(kind, version, osVer string) (string, error) {
	switch kind {
	case "bug":
		q := url.Values{"template": {"bug.yml"}, "version": {version}, "os": {feedbackOS(osVer)}}
		return repoURL + "/issues/new?" + q.Encode(), nil
	case "idea":
		return repoURL + "/issues/new?template=feature.yml", nil
	case "security":
		return repoURL + "/security/advisories/new", nil
	case "gemini-terms":
		return "https://antigravity.google/terms", nil
	case "nanobanana-key":
		return "https://aistudio.google.com/apikey", nil
	case "nanobanana-prices":
		return "https://ai.google.dev/pricing", nil
	case "nanobanana-terms":
		return "https://ai.google.dev/gemini-api/terms", nil
	}
	return "", fmt.Errorf("tipo de comentario desconocido: %q", kind)
}

// feedbackOS turns osVersion into one of the options of the form. Windows 11 still calls itself
// 10.0, with a build number of 22000 or more.
func feedbackOS(osVer string) string {
	var build int
	if _, err := fmt.Sscanf(osVer, "Windows 10.0.%d", &build); err != nil {
		return "Otro"
	}
	if build >= 22000 {
		return "Windows 11"
	}
	return "Windows 10"
}

func openFeedback(kind string) error {
	u, err := feedbackURL(kind, version, osVersion())
	if err != nil {
		return err
	}
	return openBrowser(u)
}
