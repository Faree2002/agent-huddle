package web

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	cssVar  = regexp.MustCompile(`(--[\w-]+):\s*(#[0-9a-fA-F]{6})\b`)
	cssRule = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	cssText = regexp.MustCompile(`(?:^|[;\s])color:\s*(var\(--[\w-]+\)|#[0-9a-fA-F]{3,6})`)
	cssBack = regexp.MustCompile(`background(?:-color)?:\s*(var\(--[\w-]+\)|#[0-9a-fA-F]{3,6})`)
)

// themeVars returns the colors a rule defines on top of base.
func themeVars(t *testing.T, css, selector string, base map[string]string) map[string]string {
	t.Helper()
	i := strings.Index(css, selector+" {")
	if i < 0 {
		t.Fatalf("no %s block in style.css", selector)
	}
	body := css[i : i+strings.Index(css[i:], "}")]
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for _, m := range cssVar.FindAllStringSubmatch(body, -1) {
		out[m[1]] = strings.ToLower(m[2])
	}
	return out
}

func resolve(vars map[string]string, v string) string {
	if strings.HasPrefix(v, "var(") {
		return vars[strings.TrimSuffix(strings.TrimPrefix(v, "var("), ")")]
	}
	if len(v) == 4 { // #abc
		return "#" + strings.Repeat(v[1:2], 2) + strings.Repeat(v[2:3], 2) + strings.Repeat(v[3:4], 2)
	}
	return v
}

func luminance(hex string) float64 {
	sum := 0.0
	for i, k := range []float64{.2126, .7152, .0722} {
		n, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		c := float64(n) / 255
		if c <= .03928 {
			c /= 12.92
		} else {
			c = math.Pow((c+.055)/1.055, 2.4)
		}
		sum += k * c
	}
	return sum
}

// mix is color-mix(in srgb, a p, b).
func mix(a, b string, p float64) string {
	out := "#"
	for i := 1; i < 7; i += 2 {
		x, _ := strconv.ParseUint(a[i:i+2], 16, 8)
		y, _ := strconv.ParseUint(b[i:i+2], 16, 8)
		out += fmt.Sprintf("%02x", int(math.Round(float64(x)*p+float64(y)*(1-p))))
	}
	return out
}

func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + .05) / (math.Min(x, y) + .05)
}

// Every text color must reach 4.5:1 (WCAG AA) on the background of its own rule or, without one,
// on the general backgrounds.
func TestTextContrast(t *testing.T) {
	raw, err := Files.ReadFile("style.css")
	if err != nil {
		t.Fatal(err)
	}
	css := strings.ReplaceAll(string(raw), "\r\n", "\n")
	dark := themeVars(t, css, ":root", nil)
	light := themeVars(t, css, `:root[data-theme="light"]`, dark)
	auto := themeVars(t, css, `:root[data-theme="auto"]`, dark)
	for k, v := range light {
		if auto[k] != v {
			t.Errorf("%s is %s in the light theme but %s in the automatic one", k, v, auto[k])
		}
	}
	pairs := 0
	for _, m := range cssRule.FindAllStringSubmatch(css, -1) {
		text := cssText.FindStringSubmatch(m[2])
		if text == nil {
			continue
		}
		backs := []string{"var(--bg)", "var(--panel)", "var(--panel2)"}
		if b := cssBack.FindStringSubmatch(m[2]); b != nil {
			backs = []string{b[1]}
		} else if strings.HasPrefix(text[1], "#") || strings.HasSuffix(text[1], "-fg)") {
			continue // drawn on a background set elsewhere
		}
		for name, vars := range map[string]map[string]string{"dark": dark, "light": light} {
			for _, back := range backs {
				fg, bg := resolve(vars, text[1]), resolve(vars, back)
				if fg == "" || bg == "" {
					continue
				}
				pairs++
				if c := contrast(fg, bg); c < 4.5 {
					t.Errorf("%s theme, %s: %s on %s is %.2f, want 4.5", name, strings.TrimSpace(m[1]), text[1], back, c)
				}
			}
		}
	}
	// State pills: the state color on 14 % of itself over a card.
	for name, vars := range map[string]map[string]string{"dark": dark, "light": light} {
		for _, k := range []string{"--idle", "--warn", "--bad", "--accent", "--ok"} {
			if c := contrast(vars[k], mix(vars[k], vars["--panel"], .14)); c < 4.5 {
				t.Errorf("%s theme, .pill: %s is %.2f, want 4.5", name, k, c)
			}
		}
	}
	if pairs < 40 {
		t.Fatalf("only %d pairs checked: the stylesheet is no longer parsed", pairs)
	}
}
