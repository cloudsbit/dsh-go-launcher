package wsl

import "testing"

func TestParseNPMGlobalVersion(t *testing.T) {
	out := `{
	  "version": "10.9.0",
	  "dependencies": {
	    "@deepseek-ai/dsh": {"version": "0.4.0-rc.2", "overridden": false},
	    "npm": {"version": "10.9.0"}
	  }
	}`
	got, ok := parseNPMGlobalVersion(out)
	if !ok || got != "0.4.0-rc.2" {
		t.Fatalf("parseNPMGlobalVersion() = (%q, %v), want (\"0.4.0-rc.2\", true)", got, ok)
	}
}

func TestParseNPMGlobalVersionMissing(t *testing.T) {
	for name, out := range map[string]string{
		"not installed": `{"version": "10.9.0", "problems": ["missing: @deepseek-ai/dsh"], "dependencies": {}}`,
		"empty":         "",
		"not json":      "npm error code E404",
	} {
		if got, ok := parseNPMGlobalVersion(out); ok {
			t.Errorf("%s: parseNPMGlobalVersion() = (%q, true), want no version", name, got)
		}
	}
}
