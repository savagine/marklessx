package formats

import (
	"fmt"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
	"github.com/savagine/marklessx/internal/pixelmark"
)

// pixels reports known marks inside the picture itself. Cleaning never touches
// pixels, so these are informational.
func pixels(c *core.Ctx, b []byte) {
	if !c.Opt.Deep || c.Depth > 0 {
		return
	}
	m, ok := pixelmark.Decode(b)
	if !ok {
		c.Warn("the pixels could not be decoded for deep inspection")
		return
	}
	for _, k := range pixelmark.Detect(m) {
		c.Add(core.Finding{Rule: "pixel.watermark", Where: "pixels", Tool: k.Tool, Detail: fmt.Sprintf("%s, %.0f%% of bits match", k.Name, 100*k.Match)})
	}
	if t, ok := pixelmark.Stealth(m); ok {
		c.Add(core.Finding{Rule: "pixel.stealth-prompt", Where: "low bits", Tool: meta.Tool(t, true), Detail: t})
	}
}
