package meta

import "regexp"

var fileNames = []struct {
	re         *regexp.Regexp
	kind, tool string
}{
	{regexp.MustCompile(`(?i)^chatgpt[ _-]image`), "default name of an AI tool", "OpenAI ChatGPT"},
	{regexp.MustCompile(`(?i)^dall[·.\s_-]*e[ _-]`), "default name of an AI tool", "OpenAI DALL·E"},
	{regexp.MustCompile(`(?i)^gemini_generated_image`), "default name of an AI tool", "Google AI"},
	{regexp.MustCompile(`(?i)^firefly[ _]\S+.*\d{4,}`), "default name of an AI tool", "Adobe Firefly"},
	{regexp.MustCompile(`(?i)^comfyui_\d{4,}_`), "default name of an AI tool", "ComfyUI"},
	{regexp.MustCompile(`(?i)^(grok[-_ ]image|leonardo_|ideogram[ -_]|flux[-_.]?\d|elevenlabs_)`), "default name of an AI tool", ""},
	{regexp.MustCompile(`(?i)_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}(_\d)?\.(png|jpe?g|webp|mp4)$`), "holds the prompt or an identifier", ""},
	{regexp.MustCompile(`(?i)^whatsapp (image|video|audio|ptt) \d{4}`), "shows the app and date", ""},
	{regexp.MustCompile(`(?i)^(img|vid|pxl|mvimg|screenshot|captura de pantalla|screen shot|signal|photo)[ _-]?(from )?(20\d{2}[-_.]?[01]\d[-_.]?[0-3]\d)`), "shows the date", ""},
}

// FileName says what a file's own name gives away, if anything.
func FileName(name string) (kind, tool string) {
	for _, f := range fileNames {
		if f.re.MatchString(name) {
			return f.kind, f.tool
		}
	}
	return "", ""
}
