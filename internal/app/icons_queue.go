package app

// Icons of the queue, drawn as those of icons.go are.

var (
	// iconInfinity is AutoPlay's InfinityGlyph.
	iconInfinity = strokeIcon(`<path d="M12 12C14.2 9.2 15.8 8 17.8 8A4 4 0 0 1 17.8 16C15.8 16 14.2 14.8 12 12C9.8 9.2 8.2 8 6.2 8A4 4 0 0 0 6.2 16C8.2 16 9.8 14.8 12 12Z"/>`)
	// iconXBold is the bold cross of the queue's DeleteGlyphButton, drawn
	// as small as 8 across: xmark, which a view draws Bold through
	// atWeight(iconXBold, symbolBold).
	iconXBold = strokeIcon(`<path d="M17.1 6.9 6.9 17.1"/><path d="M6.9 6.9l10.2 10.2"/>`)
)
