package ui

import (
	"io"
	"path/filepath"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	appfileops "github.com/urdadx/nukri/internal/app/fileops"
	"github.com/urdadx/nukri/internal/config/keys"
	"github.com/urdadx/nukri/internal/core"
	fsfileops "github.com/urdadx/nukri/internal/fs/fileops"
	"github.com/urdadx/nukri/internal/fs/watch"
	"github.com/urdadx/nukri/internal/kittydnd"
	"github.com/urdadx/nukri/internal/preview"
	"github.com/urdadx/nukri/internal/theme"
	"github.com/urdadx/nukri/internal/ui/browser"
)

type Model struct {
	width, height  int
	styles         Styles
	data           browser.Data
	previewPool    *PreviewPool
	searchPool     *SearchPool
	recent         *recentScanner
	visualState    *browser.VisualState
	backHistory    []historyEntry
	forwardHistory []historyEntry
	prefetchSeq    int
	lastClickPath  string
	lastClickAt    time.Time
	drag           dragState
	clipboard      appfileops.Clipboard
	status         string
	search         searchState
	dialog         *dialog   // modal for file actions, nil when closed
	terminal       io.Writer // for OSC 52 clipboard writes
	duplicates     duplicateState
	themes         ThemeCatalog
	savePreview    func(shown bool) error // remembers the preview toggle; may be nil
	placesStarted  bool
	pins           pinState
	placesVersion  int // bumped by each pin or unpin; see placesMsg
	archive        archiveState
	wheelSeq       uint64         // the last wheel move in the file list; see wheelSelection
	watcher        *watch.Watcher // refreshes the listing and preview on disk changes; may be nil
	watching       []string       // the directories last handed to watcher
}

const doubleClickWindow = 500 * time.Millisecond

// wheelSettle is how long the wheel rests before the selection's preview loads.
const wheelSettle = 80 * time.Millisecond

// wheelSettledMsg says the wheel has rested since wheel move seq.
type wheelSettledMsg struct{ seq uint64 }

type historyEntry struct {
	path         string
	selectedPath string
}

func New(t theme.Theme) Model {
	svc := preview.NewService()
	bar := progress.New(progress.WithDefaultGradient())
	bar.Width = 12
	bar.ShowPercentage = false
	return Model{width: 120, height: 32, styles: NewStyles(t), previewPool: NewPreviewPool(svc, 2), searchPool: NewSearchPool(), recent: &recentScanner{}, visualState: &browser.VisualState{}, data: browser.Data{Selected: -1, PreviewSelected: -1}, archive: archiveState{progress: bar}}
}

// WithDragOutput enables drag and drop, writing the protocol to output.
// remote, normally the kittydnd.Input, moves files to and from another machine.
func (m Model) WithDragOutput(output io.Writer, remote remoteFiles) Model {
	m.drag.output, m.drag.remote = output, remote
	return m
}

func (Model) Init() tea.Cmd { return loadFilesystem }

// Update handles a message, then points the watcher at whatever is now shown.
func (m Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	updated, cmd := m.update(message)
	if model, ok := updated.(Model); ok {
		return model.syncWatches(), cmd
	}
	return updated, cmd
}

func (m Model) update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
		m.clampPreviewOffset()
	case loadedMsg:
		// A Recent scan can finish after the user has moved on; drop it then
		// rather than pulling them back.
		if message.cwd == core.RecentPath && !m.inRecent() {
			return m, nil
		}
		// A Recent refresh keeps whatever the user selected meanwhile, and is
		// dropped when it found nothing new, so the preview doesn't flicker.
		if message.refresh {
			if sameListing(m.data.Entries, message.entries) {
				return m, nil
			}
			message.selectedPath = m.currentHistoryEntry().selectedPath
		}
		if message.cwd == m.data.CWD {
			m.keepMarks(message.entries)
		} else {
			m.clearMarks()
		}
		m.data.CWD, m.data.Entries = message.cwd, message.entries
		// The sidebar loads once, after the first listing, then keeps itself fresh.
		var places tea.Cmd
		if !m.placesStarted {
			m.placesStarted = true
			places = tea.Batch(m.loadPlaces(true), m.recent.warm())
		}
		// Only a fresh listing sets the status; a reload after a file action
		// keeps that action's message.
		if message.status != "" && m.data.Scanning {
			m.status = message.status
		}
		m.data.LoadError = ""
		m.data.Scanning = false
		m.data.Selected = -1
		m.resetPreview(false)
		if message.err != nil {
			m.data.LoadError = message.err.Error()
		}
		if len(message.entries) != 0 {
			m.data.Selected = entryIndexByPath(message.entries, message.selectedPath)
			m.resetPreview(true)
			m, load := m.requestPreview()
			return m, tea.Batch(load, loadItemCounts(message.cwd, message.entries, false), places, message.then)
		}
		return m, tea.Batch(places, message.then)
	case watch.Change:
		return m.handleFileChange(message)
	case refreshedMsg:
		return m.applyRefresh(message)
	case placesMsg:
		// Rows built before the last pin or unpin are stale.
		if message.version == m.placesVersion {
			m.data.Places = message.rows
		}
		if message.timed {
			return m, refreshPlaces()
		}
	case placesTickMsg:
		return m, m.loadPlaces(true)
	case itemCountsMsg:
		switch {
		case message.preview:
			if m.data.PreviewIsDir && m.selectedPath() == message.cwd {
				m.data.PreviewEntries = applyItemCounts(m.data.PreviewEntries, message.counts)
			}
		case message.cwd == m.data.CWD:
			m.data.Entries = applyItemCounts(m.data.Entries, message.counts)
		}
	case previewMsg:
		if message.cancelled {
			return m, nil
		}
		if m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries) && m.data.Entries[m.data.Selected].Entry.Path == message.path {
			m.data.PreviewLoading = false
			m.data.Preview = message.view
			m.data.PreviewEntries = message.entries
			m.data.PreviewIsDir = message.directory
			m.data.PreviewSelected = -1
			if message.directory && len(message.entries) > 0 {
				m.data.PreviewSelected = 0
			}
			m.data.PreviewError = ""
			if message.err != nil {
				m.data.PreviewError = message.err.Error()
			}
			m.data.PreviewMissingTool, m.data.PreviewInstallCommand = message.missingTool, message.installCommand
			// A live refresh keeps the scroll position, but the new preview may be shorter.
			m.clampPreviewOffset()
			if message.directory {
				return m, loadItemCounts(message.path, message.entries, true)
			}
		}
	case prefetchMsg:
		m.submitPrefetch(message)
	case searchMsg:
		return m.handleSearchEvent(message)
	case searchRefreshMsg:
		return m.handleSearchRefresh(message)
	case wheelSettledMsg:
		if message.seq == m.wheelSeq && m.data.PreviewLoading && m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries) {
			return m.requestPreview()
		}
	case transferMsg:
		if message.origin == transferDrop {
			m.finishDrop(message)
		}
		if message.origin == transferClipboard && message.err == nil {
			m.status = ""
		} else {
			m.status = message.statusText()
		}
		if message.origin == transferClipboard {
			m.clipboard.Pasted(message.sources, message.operation, message.failed)
		}
		if message.destination == m.data.CWD {
			return m, loadDirectory(message.destination, message.selectedPath)
		}
	case archiveMsg:
		m.archive.busy = false
		m.archive.operation = ""
		m.archive.percent = 0
		m.status = message.statusText()
		if message.err == nil && filepath.Dir(message.output) == m.data.CWD {
			return m, m.reloadCWD(message.output)
		}
	case archiveProgressMsg:
		m.archive.percent = message.percent
		return m, waitArchive(message.stream)
	case tea.MouseMsg:
		// A drag starts from the entry under the last left press. Forget it when
		// any button is released, even while a dialog has the mouse, and when a
		// press lands anywhere else, so a later drag can't pick up an old entry.
		if message.Action == tea.MouseActionRelease || message.Action == tea.MouseActionPress && message.Button == tea.MouseButtonLeft {
			m.drag.candidate = ""
		}
		if m.duplicates.open {
			return m.handleDuplicateMouse(message)
		}
		if m.archive.promptOpen || m.dialog != nil {
			return m, nil
		}
		if m.search.open {
			return m.handleSearchMouse(message)
		}
		if message.Button == tea.MouseButtonLeft && message.Action == tea.MouseActionPress {
			if path := m.sidebarPathAt(message.X, message.Y); path != "" {
				return m.navigateTo(path, "", true)
			}
			if index := m.entryIndexAt(message.X, message.Y); index >= 0 {
				m.drag.candidate = m.data.Entries[index].Entry.Path
				return m.clickEntry(index, time.Now())
			}
		}
		if m.mouseOverEntries(message.X, message.Y) {
			switch message.Button {
			case tea.MouseButtonWheelUp:
				return m.wheelSelection(-1)
			case tea.MouseButtonWheelDown:
				return m.wheelSelection(1)
			}
		}
		if m.mouseOverPreview(message.X, message.Y) {
			switch message.Button {
			case tea.MouseButtonWheelUp:
				return m, m.scrollPreview(-m.previewWheelStep())
			case tea.MouseButtonWheelDown:
				return m, m.scrollPreview(m.previewWheelStep())
			default:
				return m, nil
			}
		}
	case fileActionMsg:
		return m.handleFileActionMsg(message)
	case editorRenameMsg:
		return m.handleEditorRename(message)
	case duplicateMsg:
		return m.handleDuplicateEvent(message)
	case kittydnd.Event:
		return m.handleDndEvent(message)
	case tea.KeyMsg:
		if m.dialog != nil {
			return m.handleDialogKey(message)
		}
		if m.duplicates.open {
			return m.handleDuplicateKey(message)
		}
		if m.archive.promptOpen {
			return m.handleArchivePromptKey(message)
		}
		if m.search.open {
			if message.Type == tea.KeyEsc {
				return m.closeSearch(), nil
			}
			return m.handleSearchKey(message)
		}
		if action, ok := keys.Resolve(message.String()); ok {
			return m.handleAction(action)
		}
	}
	return m, nil
}

// handleAction runs a key-bound action in the file browser.
func (m Model) handleAction(action keys.Action) (tea.Model, tea.Cmd) {
	if m, blocked := m.blockInRecent(action); blocked {
		return m, nil
	}
	switch action {
	case keys.ActionQuit:
		return m, tea.Quit
	case keys.ActionSearch:
		return m.openSearch()
	case keys.ActionDown:
		return m.moveSelection(1)
	case keys.ActionUp:
		return m.moveSelection(-1)
	case keys.ActionOpen:
		return m.enterSelected()
	case keys.ActionParent:
		return m.goParent()
	case keys.ActionHistoryBack:
		return m.goHistoryBack()
	case keys.ActionHistoryForward:
		return m.goHistoryForward()
	case keys.ActionNextPlace:
		return m.cyclePlace(1)
	case keys.ActionPreviousPlace:
		return m.cyclePlace(-1)
	case keys.ActionPreviewPageDown:
		return m, m.scrollPreview(m.previewPageSize())
	case keys.ActionPreviewPageUp:
		return m, m.scrollPreview(-m.previewPageSize())
	case keys.ActionCreateArchive:
		return m.openArchivePrompt()
	case keys.ActionExtractArchive:
		return m.extractSelectedArchive()
	case keys.ActionCopy:
		return m.copySelected()
	case keys.ActionCut:
		return m.cutSelected()
	case keys.ActionPaste:
		return m.pasteClipboard()
	case keys.ActionCancelClipboard:
		// Esc drops the selection first, then the clipboard.
		if m.clearMarks() {
			return m, nil
		}
		return m.cancelClipboard()
	case keys.ActionToggleMark:
		return m.toggleMark()
	case keys.ActionTrash:
		return m.trashTargets()
	case keys.ActionDelete:
		return m.deleteTargets()
	case keys.ActionRename:
		if m.inTrash() {
			return m.restoreTargets()
		}
		return m.renameTargets()
	case keys.ActionEditorRename:
		return m.editorRename()
	case keys.ActionCreate:
		return m.createEntries()
	case keys.ActionCopyPath:
		return m.copyPath()
	case keys.ActionOpenDefault:
		return m.openDefault()
	case keys.ActionOpenWith:
		return m.openWith()
	case keys.ActionFindDuplicates:
		return m.openDuplicates()
	case keys.ActionThemes:
		return m.openThemePicker()
	case keys.ActionTogglePreview:
		return m.togglePreview()
	case keys.ActionTogglePin:
		return m.togglePin()
	}
	return m, nil
}

func (m Model) sidebarPathAt(x, y int) string {
	if item := m.sidebarItemAt(x, y); item != nil {
		return item.Path
	}
	return ""
}

func (m Model) sidebarItemAt(x, y int) *core.SidebarItem {
	layout := m.layout()
	if layout.SidebarWidth == 0 || x < 0 || x >= layout.SidebarWidth || y < browser.PanelContentTop || y >= m.height-1 {
		return nil
	}
	return browser.SidebarItemAt(layout.SidebarWidth, m.data.Places, y-browser.PanelContentTop)
}

func entryIndexByPath(entries []browser.Entry, path string) int {
	if path != "" {
		for index := range entries {
			if entries[index].Entry.Path == path {
				return index
			}
		}
	}
	return 0
}

func (m Model) enterSelected() (tea.Model, tea.Cmd) {
	if m.data.Selected < 0 || m.data.Selected >= len(m.data.Entries) {
		return m, nil
	}
	entry := m.data.Entries[m.data.Selected].Entry
	if entry.IsDirectory() {
		return m.navigateTo(entry.Path, "", true)
	}
	return m, openWithDefault(entry.Path)
}

func (m Model) clickEntry(index int, clickedAt time.Time) (tea.Model, tea.Cmd) {
	entry := m.data.Entries[index].Entry
	doubleClick := index == m.data.Selected && entry.Path == m.lastClickPath && clickedAt.Sub(m.lastClickAt) <= doubleClickWindow
	m.lastClickPath, m.lastClickAt = entry.Path, clickedAt
	if !doubleClick {
		return m.moveSelection(index - m.data.Selected)
	}
	m.drag.candidate = ""
	m.lastClickPath, m.lastClickAt = "", time.Time{}
	return m.enterSelected()
}

func (m Model) goParent() (tea.Model, tea.Cmd) {
	if m.data.CWD == "" {
		return m, nil
	}
	if m.inRecent() {
		return m.goToRecentFile()
	}
	parent := filepath.Dir(m.data.CWD)
	if parent == m.data.CWD {
		return m, nil
	}
	return m.navigateTo(parent, m.data.CWD, true)
}

func (m Model) cyclePlace(delta int) (tea.Model, tea.Cmd) {
	paths := make([]string, 0, len(m.data.Places))
	for _, row := range m.data.Places {
		if item := row.Item; item != nil {
			paths = append(paths, item.Path)
		}
	}
	if len(paths) == 0 {
		return m, nil
	}
	current := -1
	for index, path := range paths {
		if path == m.data.CWD {
			current = index
			break
		}
	}
	next := 0
	if current >= 0 {
		next = (current + delta + len(paths)) % len(paths)
	} else if delta < 0 {
		next = len(paths) - 1
	}
	return m.navigateTo(paths[next], "", true)
}

func (m Model) goHistoryBack() (tea.Model, tea.Cmd) {
	if len(m.backHistory) == 0 {
		return m, nil
	}
	target := m.backHistory[len(m.backHistory)-1]
	m.backHistory = m.backHistory[:len(m.backHistory)-1]
	m.forwardHistory = append(m.forwardHistory, m.currentHistoryEntry())
	return m.navigateTo(target.path, target.selectedPath, false)
}

func (m Model) goHistoryForward() (tea.Model, tea.Cmd) {
	if len(m.forwardHistory) == 0 {
		return m, nil
	}
	target := m.forwardHistory[len(m.forwardHistory)-1]
	m.forwardHistory = m.forwardHistory[:len(m.forwardHistory)-1]
	m.backHistory = append(m.backHistory, m.currentHistoryEntry())
	return m.navigateTo(target.path, target.selectedPath, false)
}

func (m Model) currentHistoryEntry() historyEntry {
	selectedPath := ""
	if m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries) {
		selectedPath = m.data.Entries[m.data.Selected].Entry.Path
	}
	return historyEntry{path: m.data.CWD, selectedPath: selectedPath}
}

func (m Model) navigateTo(path, selectedPath string, recordHistory bool) (tea.Model, tea.Cmd) {
	if path == "" {
		return m, nil
	}
	if path == m.data.CWD {
		// Choosing Recent again rescans it, as files may have changed since.
		if m.inRecent() {
			return m, m.reloadCWD(m.currentHistoryEntry().selectedPath)
		}
		return m, nil
	}
	if recordHistory && m.data.CWD != "" {
		m.backHistory = append(m.backHistory, m.currentHistoryEntry())
		m.forwardHistory = nil
	}
	m.recent.stop() // a Recent scan still running is no longer wanted
	if m.status == recentHint {
		m.status = ""
	}
	m.data.CWD = path
	m.data.Entries = nil
	m.data.Selected = -1
	m.data.LoadError = ""
	m.data.Scanning = m.inRecent()
	m.resetPreview(false)
	return m, m.reloadCWD(selectedPath)
}

func (m Model) mouseOverPreview(x, y int) bool {
	layout := m.layout()
	if layout.PreviewWidth == 0 || y < 0 || y >= m.height-1 {
		return false
	}
	if layout.Stacked {
		return x >= layout.SidebarWidth && x < m.width && y >= layout.FilesHeight
	}
	return x >= layout.SidebarWidth+layout.FilesWidth && x < m.width
}

func (m Model) mouseOverEntries(x, y int) bool {
	layout := m.layout()
	if x < layout.SidebarWidth || x >= layout.SidebarWidth+layout.FilesWidth || y < 0 || y >= m.height-1 {
		return false
	}
	return !layout.Stacked || y < layout.FilesHeight
}

func (m Model) entryIndexAt(x, y int) int {
	if !m.mouseOverEntries(x, y) || y < browser.PanelContentTop {
		return -1
	}
	visibleRows := max(0, m.layout().FilesHeight-browser.PanelChrome)
	row := y - browser.PanelContentTop
	if row >= visibleRows {
		return -1
	}
	index := browser.ListWindowStart(m.data.Selected, visibleRows) + row
	if index >= len(m.data.Entries) {
		return -1
	}
	return index
}

func (m Model) moveSelection(delta int) (tea.Model, tea.Cmd) {
	if len(m.data.Entries) == 0 {
		return m, nil
	}
	next := min(max(m.data.Selected+delta, 0), len(m.data.Entries)-1)
	if next == m.data.Selected {
		return m, nil
	}
	m.data.Selected = next
	m.wheelSeq++ // a preview a wheel move left waiting is no longer wanted
	m.resetPreview(true)
	return m.requestPreview()
}

/*
wheelSelection moves the selection for a wheel notch over the file list. A
spinning wheel or a trackpad sends notches far faster than previews render, so
the preview is not loaded for every entry passed: it loads once the wheel has
rested for wheelSettle. Keys still load it at once (moveSelection).
*/
func (m Model) wheelSelection(delta int) (tea.Model, tea.Cmd) {
	if len(m.data.Entries) == 0 {
		return m, nil
	}
	next := min(max(m.data.Selected+delta, 0), len(m.data.Entries)-1)
	if next == m.data.Selected {
		return m, nil
	}
	m.data.Selected = next
	m.resetPreview(!m.data.HidePreview)
	if m.data.HidePreview {
		return m, nil
	}
	m.wheelSeq++
	seq := m.wheelSeq
	return m, tea.Tick(wheelSettle, func(time.Time) tea.Msg { return wheelSettledMsg{seq: seq} })
}

// WithPreview starts with the preview pane shown or hidden, and remembers each
// toggle with save.
func (m Model) WithPreview(shown bool, save func(shown bool) error) Model {
	m.data.HidePreview, m.savePreview = !shown, save
	return m
}

// togglePreview hides or shows the preview pane and remembers the choice.
// Shown again, it loads the focused entry's preview at the pane's width.
func (m Model) togglePreview() (tea.Model, tea.Cmd) {
	m.data.HidePreview = !m.data.HidePreview
	if m.savePreview != nil {
		if err := m.savePreview(!m.data.HidePreview); err != nil {
			m.status = "Couldn't remember the preview setting: " + err.Error()
		}
	}
	if m.data.HidePreview || m.data.Selected < 0 || m.data.Selected >= len(m.data.Entries) {
		return m, nil
	}
	m.resetPreview(true)
	return m.requestPreview()
}

// resetPreview clears the preview pane, marking it loading when a new preview
// has been requested.
func (m *Model) resetPreview(loading bool) {
	m.data.Preview = preview.View{}
	m.data.PreviewEntries = nil
	m.data.PreviewIsDir = false
	m.data.PreviewSelected = -1
	m.data.PreviewOffset = 0
	m.data.PreviewError = ""
	m.data.PreviewMissingTool, m.data.PreviewInstallCommand = "", ""
	m.data.PreviewLoading = loading
}

// requestPreview loads the selected entry's preview and prefetches its
// neighbours. Nothing is loaded while the preview is hidden.
func (m Model) requestPreview() (Model, tea.Cmd) {
	if m.data.HidePreview {
		return m, nil
	}
	width, window, syntax := m.previewWidth(), m.initialCodeWindow(), m.styles.Theme.CodeSyntaxHighlight
	m, prefetch := schedulePrefetch(m, m.data.Entries, m.data.Selected, width, window, syntax)
	return m, tea.Batch(loadPreview(m.previewPool, m.data.Entries[m.data.Selected], width, window, syntax), prefetch)
}

func (m Model) layout() browser.Layout {
	return browser.ResolveLayout(m.width, max(1, m.height-1), !m.data.HidePreview)
}

// previewWidth is the preview pane's content width in cells.
func (m Model) previewWidth() int {
	return m.layout().PreviewWidth - browser.PanelChrome
}

// initialCodeWindow is the leading-line budget for the first render of a code
// preview. It covers the visible pane with margin so the first paint stays cheap
// for very large sources; scrolling past it triggers an incremental extend.
func (m Model) initialCodeWindow() int {
	return max(m.previewVisibleLines()*2, 40)
}

// moreCodeLines reports whether the current code preview is truncated — more
// lines exist beyond the window already rendered into View.Lines.
func (m Model) moreCodeLines() bool {
	return m.data.Preview.TotalLines > len(m.data.Preview.Lines)
}

// previewAtBottom reports whether the preview pane is scrolled to the end of the
// currently-loaded lines.
func (m Model) previewAtBottom() bool {
	return m.data.PreviewOffset >= max(0, m.previewLineCount()-m.previewVisibleLines())
}

// extendCodePreview re-renders the selected code file with a larger leading-line
// window, returning a command that updates the pane with the added lines once
// rendered. It is only scheduled when more lines actually remain.
func (m Model) extendCodePreview() tea.Cmd {
	if m.data.Selected < 0 || m.data.Selected >= len(m.data.Entries) || !m.moreCodeLines() {
		return nil
	}
	window := max(len(m.data.Preview.Lines)*2, m.initialCodeWindow())
	return loadPreview(m.previewPool, m.data.Entries[m.data.Selected], m.previewWidth(), window, m.styles.Theme.CodeSyntaxHighlight)
}

func (m *Model) scrollPreview(delta int) tea.Cmd {
	m.data.PreviewOffset += delta
	m.clampPreviewOffset()
	if delta > 0 && m.previewAtBottom() && m.moreCodeLines() {
		return m.extendCodePreview()
	}
	return nil
}

func (m Model) previewPageSize() int {
	return max(1, m.previewVisibleLines()/2)
}

func (m Model) previewWheelStep() int {
	return min(max(m.previewVisibleLines()/6, 2), 4)
}

func (m Model) previewVisibleLines() int {
	layout := m.layout()
	height := m.height - 1
	if layout.Stacked {
		height = layout.PreviewHeight
	}
	if layout.PreviewWidth == 0 {
		return 0
	}
	return max(0, height-browser.PanelChrome)
}

func (m Model) previewLineCount() int {
	switch {
	case m.data.PreviewLoading, m.data.PreviewError != "":
		return 1
	case m.data.PreviewIsDir:
		return max(1, len(m.data.PreviewEntries))
	default:
		count := 2 + len(m.data.Preview.Lines)
		if m.data.Preview.Visual != nil {
			count += 2
		}
		if m.data.Preview.Footer != "" {
			count += 2
		}
		return count
	}
}

func (m *Model) clampPreviewOffset() {
	m.data.PreviewOffset = min(max(m.data.PreviewOffset, 0), max(0, m.previewLineCount()-m.previewVisibleLines()))
}

func (m Model) View() string {
	if m.width < 24 || m.height < 10 {
		return m.styles.Root.Width(m.width).Height(m.height).Align(lipgloss.Center, lipgloss.Center).Render("Terminal too small")
	}
	bodyHeight := m.height - 1
	bodyWidth := m.width
	browserData := m.data
	browserData.Clipboard = m.clipboard.Contains
	browserData.OperationCut = m.clipboard.Operation == fsfileops.Move
	body := browser.Render(bodyWidth, bodyHeight, m.visualState, m.styles.Browser, browserData)
	operation := m.clipboardStatus()
	if archiveStatus := m.archiveStatus(); archiveStatus != "" {
		operation = archiveStatus
	}
	view := lipgloss.JoinVertical(lipgloss.Left, body, renderFooter(m.width, m.styles, m.data, operation, m.status))
	view = m.styles.Root.Width(m.width).Height(m.height).MaxWidth(m.width).MaxHeight(m.height).Render(view)
	if m.search.open {
		m.visualState.Clear()
		return m.renderSearch(view)
	}
	if m.archive.promptOpen {
		m.visualState.Clear()
		return m.renderArchivePrompt(view)
	}
	if m.duplicates.open {
		m.visualState.Clear()
		view = m.renderDuplicates(view)
	}
	if m.dialog != nil {
		m.visualState.Clear()
		return m.renderDialog(view)
	}
	return view
}
