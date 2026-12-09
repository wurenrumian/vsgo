package app

import "github.com/egoist/mygo/ui"

// Line icons for the activity rail, redrawn as one consistent set:
// 24px grid, uniform 1.8 stroke, rounded caps/joins throughout, so
// the four glyphs read at the same weight (the earlier hand paths
// mixed 1.6–2.2 strokes and square joins, which looked scratchy
// next to the soft pill buttons). They take the text color.
func iconSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + body + `</svg>`))
}

const inkRound = `stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"`

var (
	// Two overlapping sheets: the Explorer ("files") activity icon.
	iconFiles = iconSVG(
		`<path d="M8 3h11a1 1 0 0 1 1 1v13" fill="none" ` + inkRound + `/>` +
			`<path d="M6 7h9a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2Z" fill="none" ` + inkRound + `/>` +
			`<path d="M8 12h5M8 15.5h5" ` + inkRound + `/>`)
	// Magnifier: Search.
	iconSearch = iconSVG(
		`<circle cx="12" cy="12" r="6.2" fill="none" ` + inkRound + `/>` +
			`<path d="m16.4 16.4 4.1 4.1" ` + inkRound + `/>`)
	// Branch with two nodes: Source Control.
	iconBranch = iconSVG(
		`<circle cx="6" cy="5.5" r="2.6" fill="#000"/>` +
			`<circle cx="6" cy="18.5" r="2.6" fill="#000"/>` +
			`<circle cx="18" cy="7.5" r="2.6" fill="#000"/>` +
			`<path d="M6 8.1v7.8" ` + inkRound + `/>` +
			`<path d="M18 10.1v2.9c0 3-2.5 5-6 5.7" fill="none" ` + inkRound + `/>`)
	// Sun / moon for the theme toggle at the rail's foot.
	iconSun = iconSVG(
		`<circle cx="12" cy="12" r="3.6" fill="none" ` + inkRound + `/>` +
			`<path d="M12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21M5.2 5.2l1.8 1.8M17 17l1.8 1.8M18.8 5.2 17 7M7 17l-1.8 1.8" ` + inkRound + `/>`)
	iconMoon = iconSVG(
		`<path d="M21.5 14.5A8.5 8.5 0 1 1 11 4a7 7 0 0 0 10.5 10.5Z" fill="none" ` + inkRound + `/>`)
	// Monitor: the theme follows the system appearance.
	iconMonitor = iconSVG(
		`<path d="M5 4h14a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1Z" fill="none" ` + inkRound + `/>` +
			`<path d="M12 15v4M8.5 20h7" ` + inkRound + `/>`)
	// Small disclosure chevron for the workspace folder header.
	iconChevronDown = iconSVG(
		`<path d="M5 9l7 7 7-7" fill="none" ` + inkRound + `/>`)
)
