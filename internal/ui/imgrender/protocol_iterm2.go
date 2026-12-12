package imgrender

import (
	"encoding/base64"
	"fmt"
)

// iterm2Protocol preserves the original PNG and uses documented cell units.
// Fullscreen uses the managed Display for clipping and physical-pixel sizing.
type iterm2Protocol struct{}

func (p *iterm2Protocol) Name() string { return "iTerm2 inline" }
func (p *iterm2Protocol) Render(data []byte, width, height int) string {
	return fmt.Sprintf("\x1b]1337;File=inline=1;width=%d;height=%d;preserveAspectRatio=1:%s\x07\n", width, height, base64.StdEncoding.EncodeToString(data))
}
