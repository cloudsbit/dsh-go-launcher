package platform

import (
	"strings"
	"testing"
)

// The script builds its reports from SchemeReport, so what it logs must be
// what ParseSchemeReport reads.
func TestTitleBarThemeScriptReportsReadableScheme(t *testing.T) {
	if !strings.Contains(TitleBarThemeScript, SchemeReport) {
		t.Fatal("TitleBarThemeScript does not log with SchemeReport")
	}
	for _, scheme := range []string{"dark", "light"} {
		dark, ok := ParseSchemeReport(SchemeReport + scheme)
		if !ok || dark != (scheme == "dark") {
			t.Errorf("a report of %q parses as (%v, %v)", scheme, dark, ok)
		}
	}
}

func TestParseSchemeReport(t *testing.T) {
	for _, tc := range []struct {
		text string
		dark bool
		ok   bool
	}{
		{SchemeReport + "dark", true, true},
		{SchemeReport + "light", false, true},
		{SchemeReport + "dark \n", true, true}, // a console may end the line
		{SchemeReport + "Dark", false, false},
		{"page " + SchemeReport + "dark", false, false},
		{"something else", false, false},
		{"", false, false},
		{SchemeReport, false, false},
		{SchemeReport + "dark\nmore", false, false},
	} {
		dark, ok := ParseSchemeReport(tc.text)
		if dark != tc.dark || ok != tc.ok {
			t.Errorf("ParseSchemeReport(%q) = (%v, %v), want (%v, %v)", tc.text, dark, ok, tc.dark, tc.ok)
		}
	}
}

func TestSplitMessage(t *testing.T) {
	caption, detail := SplitMessage("DSH Web 在 2m0s 内未就绪。\n\nDSH not ready: timeout\n\n查看日志: C:\\log")
	if caption != "DSH Web 在 2m0s 内未就绪。" {
		t.Errorf("caption = %q", caption)
	}
	if detail != "DSH not ready: timeout\n\n查看日志: C:\\log" {
		t.Errorf("detail = %q", detail)
	}

	if c, d := SplitMessage("only a caption"); c != "only a caption" || d != "" {
		t.Errorf("SplitMessage of a single line = (%q, %q)", c, d)
	}
}
