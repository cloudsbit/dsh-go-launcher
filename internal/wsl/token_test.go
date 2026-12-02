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
