package update

import (
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	for _, s := range []string{"v0.4.0-rc.2", "0.4.0-rc.2", " 0.4.1-alpha.1 ", "1.2.3", "v1.2.3+build.5"} {
		if _, err := parseVersion(s); err != nil {
			t.Errorf("parseVersion(%q) = %v, want no error", s, err)
		}
	}
	for _, s := range []string{"", "v", "1.2", "1.2.3.4", "1.2.x", "vscode-v1.2.3", "1.2.3-", "1.2.3-rc..1", "1.2.3-rc_1"} {
		if _, err := parseVersion(s); err == nil {
			t.Errorf("parseVersion(%q) = nil error, want an error", s)
		}
	}
}

func TestCompare(t *testing.T) {
	// Each pair is ordered: the first version must rank below the second.
	pairs := [][2]string{
		{"v0.3.0-rc.5", "v0.4.0-alpha.1"},
		{"v0.4.0-alpha.1", "v0.4.0-alpha.2"},
		{"v0.4.0-alpha.3", "v0.4.0-rc.1"},
		{"v0.4.0-rc.2", "v0.4.0-rc.10"},
		{"v0.4.0-rc.2", "v0.4.0"},
		{"v0.4.0-rc.2", "v0.4.1-alpha.1"},
		{"v0.4.1-alpha.1", "v0.10.0"},
		{"v0.4.0-alpha", "v0.4.0-alpha.1"},
		{"v0.4.0-1", "v0.4.0-alpha"},
	}
	for _, p := range pairs {
		lower, err := parseVersion(p[0])
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", p[0], err)
		}
		higher, err := parseVersion(p[1])
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", p[1], err)
		}
		if lower.compare(higher) >= 0 {
			t.Errorf("%s must rank below %s", p[0], p[1])
		}
		if higher.compare(lower) <= 0 {
			t.Errorf("%s must rank above %s", p[1], p[0])
		}
	}
	same, _ := parseVersion("v0.4.0-rc.2")
	plain, _ := parseVersion("0.4.0-rc.2")
	if same.compare(plain) != 0 {
		t.Error("a v prefix must not change a version")
	}
}

func TestParseReleases(t *testing.T) {
	body := `[
	  {"tag_name": "dsh-v0.4.0-rc.1", "html_url": "https://example.com/rc1", "draft": false},
	  {"tag_name": "dsh-v0.4.1-alpha.1", "html_url": "https://example.com/alpha1", "draft": false},
	  {"tag_name": "dsh-v0.4.0-rc.2", "html_url": "https://example.com/rc2", "draft": false},
	  {"tag_name": "dsh-v0.5.0", "html_url": "https://example.com/draft", "draft": true},
	  {"tag_name": "vscode-v1.2.3", "html_url": "https://example.com/other", "draft": false}
	]`
	got, err := parseReleases(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parseReleases: %v", err)
	}
	want := []string{"v0.4.1-alpha.1", "v0.4.0-rc.2", "v0.4.0-rc.1"}
	if len(got) != len(want) {
		t.Fatalf("parseReleases() = %v, want %d releases", got, len(want))
	}
	for i, v := range want {
		if got[i].Version != v {
			t.Errorf("release %d = %q, want %q", i, got[i].Version, v)
		}
	}
	if got[0].URL != "https://example.com/alpha1" {
		t.Errorf("URL = %q, want the release page", got[0].URL)
	}
}

func TestNewerThan(t *testing.T) {
	releases := []Release{
		{Version: "v0.4.1-alpha.1"},
		{Version: "v0.4.0-rc.2"},
		{Version: "v0.4.0-rc.1"},
		{Version: "v0.3.0-rc.5"},
	}
	got, err := NewerThan(releases, "0.4.0-rc.1")
	if err != nil {
		t.Fatalf("NewerThan: %v", err)
	}
	want := []string{"v0.4.1-alpha.1", "v0.4.0-rc.2"}
	if len(got) != len(want) {
		t.Fatalf("NewerThan() = %v, want %v", got, want)
	}
	for i, v := range want {
		if got[i].Version != v {
			t.Errorf("release %d = %q, want %q", i, got[i].Version, v)
		}
	}
	if got, err := NewerThan(releases, "0.4.1-alpha.1"); err != nil || len(got) != 0 {
		t.Fatalf("NewerThan(latest) = (%v, %v), want no release", got, err)
	}
	if _, err := NewerThan(releases, "not a version"); err == nil {
		t.Fatal("an unparsable current version must be an error")
	}
}
