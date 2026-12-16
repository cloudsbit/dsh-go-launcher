package wsl

import "testing"

// utf16LE encodes s the way wsl.exe writes its own diagnostics (no BOM).
func utf16LE(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, r := range s {
		if r > 0xFFFF {
			r = '?'
		}
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestDecodeWSLOutputUTF16LE(t *testing.T) {
	want := "A connection attempt failed because the connected party did not properly respond. Error code: Wsl/Service/0x8007274c\r\n"
	if got := decodeWSLOutput(utf16LE(want)); got != want {
		t.Fatalf("decodeWSLOutput(utf16le) = %q, want %q", got, want)
	}

	withBOM := append([]byte{0xFF, 0xFE}, utf16LE(want)...)
	if got := decodeWSLOutput(withBOM); got != want {
		t.Fatalf("decodeWSLOutput(utf16le+BOM) = %q, want %q", got, want)
	}
}

func TestDecodeWSLOutputKeepsUTF8(t *testing.T) {
	// Linux-side output is UTF-8 and must pass through untouched, including
	// CJK text and the launch URL line with its token.
	for _, want := range []string{
		"active\n",
		"dsh web: http://127.0.0.1:5080/?token=abc\n",
		"已启动 dsh-web.service\n",
	} {
		if got := decodeWSLOutput([]byte(want)); got != want {
			t.Fatalf("decodeWSLOutput(%q) = %q, want unchanged", want, got)
		}
	}
}
