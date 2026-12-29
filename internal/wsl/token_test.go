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
	out := "Dec 02 11:39:48 host dsh[1]: dsh web: http://127.0.0.1:5080/?token=abc\n" +
		"-- Cursor: s=7f1a9c3d2b5e4f6081a2b3c4d5e6f708;i=1234;b=9abcdef0c1d2e3f405162738495a6b7c;d=2026-12-02 10:39:48;" //nolint:line-length
	got := parseJournalCursor(out)
	want := "s=7f1a9c3d2b5e4f6081a2b3c4d5e6f708;i=1234;b=9abcdef0c1d2e3f405162738495a6b7c;d=2026-12-02 10:39:48;"
	if got != want {
		t.Fatalf("parseJournalCursor() = %q, want %q", got, want)
	}
	if parseJournalCursor("no cursor here") != "" {
		t.Fatal("output without a cursor line must yield an empty cursor")
	}
}
