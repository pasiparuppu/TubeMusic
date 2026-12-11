package app

// The shell's icons (ui_shell.go), drawn as icons.go draws its own.
var (
	// iconHamburger opens and closes the navigation pane, as WinUI's
	// GlobalNavigationButton.
	iconHamburger = strokeIcon(`<path d="M3.85 5.85h16.3"/><path d="M3.85 12h16.3"/><path d="M3.85 18.15h16.3"/>`)
	// iconLibrary is the Library section: records on a shelf.
	iconLibrary = strokeIcon(`<rect x="2.31" y="4.4" width="3.2" height="15.2" rx="1.25"/><rect x="9.41" y="6.6" width="3.2" height="13" rx="1.25"/><rect x="-3.2" y="-14" width="3.2" height="14" rx="1.25" transform="translate(19.46 19.8) rotate(10)"/>`)
	// iconChevron is the small chevron of a section that opens and closes,
	// pointing down while it's closed.
	iconChevron = strokeIcon(`<path d="M4.4 8 12 16l7.6-8"/>`)
	// iconVolumeUp and iconVolumeDown raise and lower the volume.
	iconVolumeUp   = strokeIcon(`<path d="M2.4 9.8A1.5 1.5 0 0 1 3.9 8.3H6.2L10.5 4.63C11.2 4.13 12.4 4.48 12.4 5.38V18.62C12.4 19.52 11.2 19.87 10.5 19.37L6.2 15.7H3.9A1.5 1.5 0 0 1 2.4 14.2Z"/><path d="M17 12h4.6"/><path d="M19.3 9.7v4.6"/>`)
	iconVolumeDown = strokeIcon(`<path d="M2.4 9.8A1.5 1.5 0 0 1 3.9 8.3H6.2L10.5 4.63C11.2 4.13 12.4 4.48 12.4 5.38V18.62C12.4 19.52 11.2 19.87 10.5 19.37L6.2 15.7H3.9A1.5 1.5 0 0 1 2.4 14.2Z"/><path d="M17 12h4.6"/>`)
	// iconGoTo goes to what plays.
	iconGoTo = strokeIcon(`<path d="M3.85 19.17V14.28A5.98 5.98 0 0 1 9.83 8.31H20.15"/><path d="M16.67 4.83 20.15 8.31l-3.48 3.48"/>`)
)
