package imgrender

import "fmt"

// kittyProtocol is the standalone inline path. Fullscreen uses Display, which
// retains uploads and owns placements. Both transport the original PNG bytes.
type kittyProtocol struct{}

func (p *kittyProtocol) Name() string { return "Kitty graphics" }
func (p *kittyProtocol) Render(data []byte, width, height int) string {
	return kittyChunks(data, fmt.Sprintf("a=T,f=100,t=d,q=2,c=%d,r=%d", width, height), func(s string) string { return s }) + "\n"
}
