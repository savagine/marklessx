package meta

import "testing"

func TestTools(t *testing.T) {
	for _, c := range []struct{ key, value, tool string }{
		{"Software", "Grok", "xAI Grok"},
		{"Software", "Aurora HDR 2019", ""}, // a photo editor
		{"Software", "Adobe Lightroom 14", ""},
		{"Comment", "a kling-on and some flux", ""},
		{"Software", "ComfyUI", "ComfyUI"},
	} {
		if got := Classify(c.key, c.value).Tool; got != c.tool {
			t.Errorf("%s %q: tool %q, want %q", c.key, c.value, got, c.tool)
		}
	}
}

func TestFileName(t *testing.T) {
	for name, want := range map[string]bool{
		"ChatGPT Image Dec 28, 2026.png": true, "IMG_20261228_101500.jpg": true, "WhatsApp Image 2026-12-28 at 10.15.00.jpeg": true,
		"holiday.jpg": false, "report-2026.pdf": false, "photo.png": false,
	} {
		if kind, _ := FileName(name); (kind != "") != want {
			t.Errorf("%s: %q", name, kind)
		}
	}
}
