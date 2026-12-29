package wsl

import "testing"

func TestParseLaunchURL(t *testing.T) {
	journal := `Dec 02 11:39:48 host dsh[1]: dsh web: http://127.0.0.1:5080/?token=oldtoken
Dec 02 11:39:49 host dsh[1]: dsh web: https://example.com/app/?x=1&token=newtoken
Dec 02 11:40:00 host dsh[1]: unrelated log line`
	got, ok := parseLaunchURL(journal)
	if !ok {
		t.Fatal("expected to find a launch URL")
	}
	want := "https://example.com/app/?x=1&token=newtoken"
	if got != want {
		t.Fatalf("parseLaunchURL() = %q, want %q", got, want)
	}
}

func TestParseLaunchURLRequiresToken(t *testing.T) {
	journal := "dsh web: http://127.0.0.1:5080/\ndsh web: ftp://host/x?token=abc"
	if _, ok := parseLaunchURL(journal); ok {
		t.Fatal("URL without a token, or with a non-http scheme, must be ignored")
	}
}

func TestParseLaunchURLNone(t *testing.T) {
	if _, ok := parseLaunchURL("nothing interesting here"); ok {
		t.Fatal("expected no launch URL")
	}
}

func TestParseJournalCursor(t *testing.T) {
	want := "s=db9628820aee48ba85ad4523dacb1c1d;i=168650;b=405ab1cf7b8549a7bf8a708e28643215;m=5f2d946ad7;t=663bb4f00d608;x=45b6df4823b5b0a5"
	// Verbatim format of journalctl --show-cursor on systemd 255 (lowercase).
	lower := "Dec 29 08:59:55 dsh[3718677]: some log line\n-- cursor: " + want + "\n"
	upper := "Dec 29 08:59:55 dsh[3718677]: some log line\n-- Cursor: " + want + "\n"
	for name, out := range map[string]string{"lowercase systemd 255": lower, "capitalized": upper} {
		if got := parseJournalCursor(out); got != want {
			t.Fatalf("%s: parseJournalCursor() = %q, want %q", name, got, want)
		}
	}
	if parseJournalCursor("no cursor here") != "" || parseJournalCursor("-- cursor: ") != "" {
		t.Fatal("output without a cursor must yield an empty cursor")
	}
}

func TestFetchLaunchURLAfterRefusesEmptyCursor(t *testing.T) {
	// Must not touch wsl/journal at all, and must not return a stale token.
	if got, err := FetchLaunchURLAfter(t.Context(), "Ubuntu", "dsh-web.service", ""); err == nil || got != "" {
		t.Fatalf("FetchLaunchURLAfter with no cursor = (%q, %v), want an error and no URL", got, err)
	}
}
