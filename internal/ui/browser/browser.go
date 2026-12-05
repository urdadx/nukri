package browser

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fileinfo"
	"github.com/urdadx/nukri/internal/preview"
)

type Entry struct {
	Entry     core.Entry
	Facts     fileinfo.FileFacts
	Icon      string
	IconColor string
	ItemCount *int
	// Location is the folder shown after the name, for listings such as
	// Recent that mix files from many folders; "" for none.
	Location string
}

type Data struct {
	CWD             string
	Places          []core.SidebarRow
	Entries         []Entry
	Selected        int
	Preview         preview.View
	PreviewEntries  []Entry
	PreviewIsDir    bool
	PreviewSelected int
	PreviewOffset   int
	PreviewLoading  bool
	PreviewError    string
	// PreviewMissingTool names the tool the preview needs, which the pane
	// highlights with PreviewInstallCommand, the command that installs it.
	PreviewMissingTool    string
	PreviewInstallCommand string
	LoadError             string
	// Scanning means the listing is still being gathered, as Recent's is.
	Scanning bool
	// Clipboard reports whether a path is waiting to be pasted; nil for none.
	Clipboard    func(path string) bool
	OperationCut bool
	// Marked holds the paths picked with multi-select.
	Marked map[string]bool
	// HidePreview leaves the preview pane out, giving the files its room.
	HidePreview bool
}

type Styles struct {
	RootFG, RootBG, PanelFG, PanelBG, PanelBorder, ActiveBorder    lipgloss.Color
	Path, Directory, SelectedFG, SelectedBG, Muted                 lipgloss.Color
	OperationCopy, OperationCut                                    lipgloss.Color
	SidebarFG, SidebarBG, SidebarTitle, SidebarBorder, SidebarIcon lipgloss.Color
	SidebarSelectedFG, SidebarSelectedBG                           lipgloss.Color
}

func Render(width, height int, visualState *VisualState, styles Styles, data Data) string {
	layout := ResolveLayout(width, height, !data.HidePreview)
	if layout.PreviewWidth == 0 {
		visualState.Clear() // no pane to draw a preview image in
	}
	if layout.FilesWidth == width {
		return RenderEntries(width, height, styles, data)
	}
	if layout.Stacked {
		content := lipgloss.JoinVertical(lipgloss.Left,
			RenderEntries(layout.FilesWidth, layout.FilesHeight, styles, data),
			RenderPreview(layout.PreviewWidth, layout.PreviewHeight, layout.SidebarWidth+2, layout.FilesHeight+3, visualState, styles, data),
		)
		return lipgloss.JoinHorizontal(lipgloss.Top, RenderSidebar(layout.SidebarWidth, height, styles, data), content)
	}
	parts := []string{RenderSidebar(layout.SidebarWidth, height, styles, data), RenderEntries(layout.FilesWidth, height, styles, data)}
	if layout.PreviewWidth > 0 {
		parts = append(parts, RenderPreview(layout.PreviewWidth, height, layout.SidebarWidth+layout.FilesWidth+2, 3, visualState, styles, data))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}
