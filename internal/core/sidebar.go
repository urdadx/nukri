package core

type SidebarItemKind int

const (
	Home SidebarItemKind = iota
	Desktop
	Documents
	Downloads
	Pictures
	Music
	Videos
	Root
	Trash
	Recent
	Custom
	Device
)

/*
RecentPath stands in for a folder path while the Recent place is open. Recent
lists files from many folders, so it has no real path; this one can't be
mistaken for one because real paths are absolute.
*/
const RecentPath = "recent://"

type SidebarItem struct {
	Kind         SidebarItemKind
	Title        string
	Icon         string
	IdentityPath string
	Path         string
	Removable    bool
}

func NewSidebarItem(kind SidebarItemKind, title, icon, path, identityPath string) SidebarItem {
	return SidebarItem{
		Kind:         kind,
		Title:        title,
		Icon:         icon,
		IdentityPath: identityPath,
		Path:         path,
		Removable:    false,
	}
}

type SidebarRow struct {
	Section string
	Item    *SidebarItem
}
