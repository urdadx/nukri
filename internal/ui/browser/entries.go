package browser

import (
	"fmt"

	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fs/recent"
)

// recentWindow is how far back Recent looks, in words, such as "7 days".
var recentWindow = fmt.Sprintf("%d days", int(recent.DefaultMaxAge.Hours()/24))

func RenderEntries(width, height int, s Styles, data Data) string {
	title := data.CWD
	icon := "󰉖"
	switch title {
	case "":
		title = "Loading..."
	case core.RecentPath:
		icon, title = "󰅐", "Recent · changed in the last "+recentWindow
	}
	return panel(RenderList(width-PanelChrome, height-PanelChrome, s, data), " "+icon+"  "+truncate(title, max(1, width-10))+" ", width, height, s.PanelFG, s.PanelBG, s.ActiveBorder, s.Path)
}
