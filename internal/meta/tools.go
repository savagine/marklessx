// Package meta interprets the metadata that every container carries in its own
// way: EXIF, XMP, IPTC and key/value tags. It decides what each field reveals.
package meta

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tool struct {
	name string
	// any matches in free text; field only in fields that name software, since
	// words such as "sora", "flux" or "muse" are ordinary names elsewhere.
	any, field []string
}

var tools = []tool{
	{"OpenAI GPT Image", []string{"gpt-image", "gpt image"}, nil},
	{"OpenAI DALL·E", []string{"dall-e", "dall·e", "dalle-2", "dalle-3", "dalle 3"}, []string{"dalle"}},
	{"OpenAI Sora", []string{"openai sora", "sora-2", "sora 2"}, []string{"sora"}},
	{"OpenAI ChatGPT", []string{"chatgpt", "gpt-4o", "gpt-4", "gpt-5"}, nil},
	{"OpenAI", []string{"openai"}, nil},
	{"Google Gemini", []string{"google gemini", "gemini-2", "gemini-3", "nano banana", "nano-banana"}, []string{"gemini"}},
	{"Google Imagen", []string{"google imagen", "imagen-3", "imagen-4", "imagen 3", "imagen 4"}, []string{"imagen"}},
	{"Google Veo", []string{"google veo", "veo-2", "veo-3", "veo 2", "veo 3"}, []string{"veo"}},
	{"Google Lyria", nil, []string{"lyria"}},
	{"Google AI", []string{"google ai", "google generative ai", "google c2pa core generator", "synthid", "made with google ai"}, nil},
	{"Midjourney", []string{"midjourney"}, nil},
	{"Adobe Firefly", []string{"adobe firefly", "adobe_firefly", "firefly image"}, []string{"firefly"}},
	{"FLUX (Black Forest Labs)", []string{"black forest labs", "flux.1", "flux.2", "flux1", "flux-dev", "flux-schnell", "flux-pro"}, []string{"flux", "bfl"}},
	{"Stable Diffusion", []string{"stable diffusion", "stable-diffusion", "stablediffusion", "stability ai", "stability.ai", "sdxl", "dreamstudio"}, nil},
	{"ComfyUI", []string{"comfyui"}, nil},
	{"AUTOMATIC1111", []string{"automatic1111", "a1111"}, nil},
	{"InvokeAI", []string{"invokeai", "invoke ai", "invoke-ai"}, nil},
	{"Fooocus", []string{"fooocus"}, nil},
	{"SwarmUI", []string{"swarmui"}, nil},
	{"Draw Things", []string{"draw things"}, nil},
	{"NovelAI", []string{"novelai"}, nil},
	{"Ideogram", []string{"ideogram ai", "ideogram.ai"}, []string{"ideogram"}},
	{"Recraft", []string{"recraft.ai", "recraft ai"}, []string{"recraft"}},
	{"Leonardo.Ai", []string{"leonardo.ai", "leonardo ai"}, nil},
	{"Krea", []string{"krea.ai", "krea ai"}, []string{"krea"}},
	{"Microsoft Designer", []string{"microsoft designer", "bing image creator", "copilot designer", "microsoft responsible ai"}, nil},
	{"Microsoft Copilot", []string{"microsoft copilot"}, []string{"copilot"}},
	{"Meta AI", []string{"meta ai", "imagined with ai", "meta movie gen"}, nil},
	{"xAI Grok", []string{"x.ai", "xai grok", "grok imagine", "grok-2-image"}, []string{"grok", "xai"}},
	{"Anthropic Claude", []string{"anthropic", "claude.ai", "claude code"}, []string{"claude"}},
	{"Runway", []string{"runwayml", "runway gen", "runway ai"}, []string{"runway"}},
	{"Pika", []string{"pika labs", "pika.art"}, []string{"pika"}},
	{"Luma", []string{"luma ai", "luma dream machine", "lumalabs", "luma labs"}, []string{"luma"}},
	{"Kling", []string{"kling ai", "klingai", "kling-v", "可灵"}, []string{"kling"}},
	{"Vidu", []string{"vidu ai", "vidu.com"}, []string{"vidu"}},
	{"Hailuo / MiniMax", []string{"hailuo", "海螺ai", "minimax"}, nil},
	{"PixVerse", []string{"pixverse"}, nil},
	{"Seedream / Seedance (ByteDance)", []string{"seedream", "seedance", "doubao", "豆包", "volcengine", "volcano engine", "byteplus"}, nil},
	{"Jimeng / Dreamina", []string{"jimeng", "即梦", "dreamina"}, nil},
	{"Qwen / Wan (Alibaba)", []string{"qwen-image", "qwen image", "tongyi", "通义", "wanx", "wan2.", "wan 2."}, []string{"qwen", "wan"}},
	{"Hunyuan (Tencent)", []string{"hunyuan", "混元"}, nil},
	{"ERNIE (Baidu)", []string{"文心一格", "ernie-vilg", "ernie-image"}, nil},
	{"CogView / Zhipu", []string{"cogview", "cogvideo", "智谱", "zhipu"}, nil},
	{"LTX", []string{"ltx video", "ltx-video", "ltx-2", "lightricks"}, nil},
	{"Genmo", []string{"genmo", "mochi 1"}, nil},
	{"Haiper", []string{"haiper"}, nil},
	{"HeyGen", []string{"heygen"}, nil},
	{"Synthesia", []string{"synthesia.io"}, []string{"synthesia"}},
	{"Suno", []string{"suno ai", "suno.ai", "suno.com", "made with suno"}, []string{"suno"}},
	{"Udio", []string{"udio.com"}, []string{"udio", "uncharted labs"}},
	{"ElevenLabs", []string{"elevenlabs", "eleven labs"}, nil},
	{"Riffusion", []string{"riffusion"}, nil},
	{"Stable Audio", []string{"stable audio", "stable-audio"}, nil},
	{"AIVA", []string{"aiva.ai"}, []string{"aiva"}},
	{"Mubert", []string{"mubert"}, nil},
	{"Boomy", []string{"boomy.com"}, []string{"boomy"}},
	{"Amazon Nova / Titan", []string{"amazon nova", "nova canvas", "nova reel", "titan image generator", "amazon bedrock"}, nil},
	{"Canva AI", []string{"canva ai", "magic media"}, nil},
	{"NightCafe", []string{"nightcafe"}, nil},
	{"Craiyon", []string{"craiyon"}, nil},
	{"DeepAI", []string{"deepai"}, nil},
	{"Freepik AI", []string{"freepik ai", "freepik pikaso", "freepik mystic"}, nil},
	{"Reve", []string{"reve image", "reve.art"}, nil},
	{"Bria", []string{"bria.ai", "bria ai"}, nil},
	{"Topaz AI", []string{"topaz gigapixel ai", "topaz photo ai", "topaz video ai"}, nil},
}

// Tool returns the AI tool named in s, or "". Set software for fields whose
// purpose is to name the producing program.
func Tool(s string, software bool) string {
	if len(s) > 1<<20 {
		s = s[:1<<20]
	}
	low := strings.ToLower(s)
	for _, t := range tools {
		for _, p := range t.any {
			if word(low, p) {
				return t.name
			}
		}
	}
	if software {
		for _, t := range tools {
			for _, p := range t.field {
				if word(low, p) {
					return t.name
				}
			}
		}
	}
	return ""
}

// word finds p in s where it is not part of a longer word.
func word(s, p string) bool {
	alnum := func(r rune) bool { return r < 0x250 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	first, _ := utf8.DecodeRuneInString(p)
	last, _ := utf8.DecodeLastRuneInString(p)
	for from := 0; ; {
		i := strings.Index(s[from:], p)
		if i < 0 {
			return false
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		after, _ := utf8.DecodeRuneInString(s[i+len(p):])
		if !(alnum(first) && i > 0 && alnum(before)) &&
			!(alnum(last) && i+len(p) < len(s) && unicode.IsLetter(after) && alnum(after)) {
			return true
		}
		from = i + len(p)
	}
}
