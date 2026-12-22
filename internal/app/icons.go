package app

import "github.com/egoist/mygo/ui"

// Line icons for the activity rail, redrawn as one consistent set:
// 24px grid, uniform 1.8 stroke, rounded caps/joins throughout, so
func iconSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + body + `</svg>`))
}

const inkRound = `stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"`

var (
	iconFiles = iconSVG(
		`<path d="M8 3h11a1 1 0 0 1 1 1v13" fill="none" ` + inkRound + `/>` +
			`<path d="M6 7h9a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2Z" fill="none" ` + inkRound + `/>` +
			`<path d="M8 12h5M8 15.5h5" ` + inkRound + `/>`)
	iconSearch = iconSVG(
		`<circle cx="12" cy="12" r="6.2" fill="none" ` + inkRound + `/>` +
			`<path d="m16.4 16.4 4.1 4.1" ` + inkRound + `/>`)
	iconBranch = iconSVG(
		`<circle cx="6" cy="5.5" r="2.6" fill="#000"/>` +
			`<circle cx="6" cy="18.5" r="2.6" fill="#000"/>` +
			`<circle cx="18" cy="7.5" r="2.6" fill="#000"/>` +
			`<path d="M6 8.1v7.8" ` + inkRound + `/>` +
			`<path d="M18 10.1v2.9c0 3-2.5 5-6 5.7" fill="none" ` + inkRound + `/>`)
	iconBranchOutline = iconSVG(
		`<circle cx="6" cy="6" r="2.8" fill="none" ` + inkRound + `/>` +
			`<circle cx="6" cy="18" r="2.8" fill="none" ` + inkRound + `/>` +
			`<circle cx="18" cy="6" r="2.8" fill="none" ` + inkRound + `/>` +
			`<path d="M6 8.8v6.4" fill="none" ` + inkRound + `/>` +
			`<path d="M18 8.8A9.2 9.2 0 0 1 8.8 18" fill="none" ` + inkRound + `/>`)
	iconSun = iconSVG(
		`<circle cx="12" cy="12" r="3.6" fill="none" ` + inkRound + `/>` +
			`<path d="M12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21M5.2 5.2l1.8 1.8M17 17l1.8 1.8M18.8 5.2 17 7M7 17l-1.8 1.8" ` + inkRound + `/>`)
	iconMoon = iconSVG(
		`<path d="M21.5 14.5A8.5 8.5 0 1 1 11 4a7 7 0 0 0 10.5 10.5Z" fill="none" ` + inkRound + `/>`)
	iconMonitor = iconSVG(
		`<path d="M5 4h14a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1Z" fill="none" ` + inkRound + `/>` +
			`<path d="M12 15v4M8.5 20h7" ` + inkRound + `/>`)
	iconChevronDown = iconSVG(
		`<path d="M5 9l7 7 7-7" fill="none" ` + inkRound + `/>`)
	iconChevronRight = iconSVG(
		`<path d="M9 5l7 7-7 7" fill="none" ` + inkRound + `/>`)
	iconFilePlus = iconSVG(
		`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" fill="none" ` + inkRound + `/>` +
			`<path d="M14 2v4a2 2 0 0 0 2 2h4" fill="none" ` + inkRound + `/>` +
			`<path d="M9 15h6M12 18v-6" fill="none" ` + inkRound + `/>`)
	iconFolderPlus = iconSVG(
		`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" fill="none" ` + inkRound + `/>` +
			`<path d="M12 10v6M9 13h6" fill="none" ` + inkRound + `/>`)
	iconRefresh = iconSVG(
		`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8" fill="none" ` + inkRound + `/>` +
			`<path d="M21 3v5h-5" fill="none" ` + inkRound + `/>` +
			`<path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16" fill="none" ` + inkRound + `/>` +
			`<path d="M8 16H3v5" fill="none" ` + inkRound + `/>`)
	iconCollapseAll = iconSVG(
		`<path d="m7 20 5-5 5 5" fill="none" ` + inkRound + `/>` +
			`<path d="m7 4 5 5 5-5" fill="none" ` + inkRound + `/>`)
	iconExpandAll = iconSVG(
		`<path d="m7 15 5 5 5-5" fill="none" ` + inkRound + `/>` +
			`<path d="m7 9 5-5 5 5" fill="none" ` + inkRound + `/>`)
	iconFolder = iconSVG(
		`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" fill="none" ` + inkRound + `/>`)
	iconGlobe = iconSVG(
		`<circle cx="12" cy="12" r="8.5" fill="none" ` + inkRound + `/>` +
			`<path d="M3.5 12h17M12 3.5c2.5 2.4 3.8 5.2 3.8 8.5s-1.3 6.1-3.8 8.5c-2.5-2.4-3.8-5.2-3.8-8.5S9.5 5.9 12 3.5Z" fill="none" ` + inkRound + `/>`)
	iconTerminal = iconSVG(
		`<path d="m4 17 6-6-6-6M12 19h8" fill="none" ` + inkRound + `/>`)
	iconSliders = iconSVG(
		`<path d="M3 6h9M16 6h5M3 12h5M12 12h9M3 18h11M18 18h3" fill="none" ` + inkRound + `/>` +
			`<circle cx="14" cy="6" r="2" fill="none" ` + inkRound + `/>` +
			`<circle cx="10" cy="12" r="2" fill="none" ` + inkRound + `/>` +
			`<circle cx="16" cy="18" r="2" fill="none" ` + inkRound + `/>`)
	iconLock = iconSVG(
		`<rect x="5" y="10.5" width="14" height="9.5" rx="2" fill="none" ` + inkRound + `/>` +
			`<path d="M8.5 10.5V8a3.5 3.5 0 0 1 7 0v2.5" fill="none" ` + inkRound + `/>` +
			`<path d="M12 14.5v2" fill="none" ` + inkRound + `/>`)
	iconWindow = iconSVG(
		`<rect x="3.5" y="4.5" width="17" height="15" rx="2" fill="none" ` + inkRound + `/>` +
			`<path d="M3.5 9h17" fill="none" ` + inkRound + `/>`)
	iconEye = iconSVG(
		`<path d="M2 12s3.5-6.5 10-6.5S22 12 22 12s-3.5 6.5-10 6.5S2 12 2 12Z" fill="none" ` + inkRound + `/>` +
			`<circle cx="12" cy="12" r="3" fill="none" ` + inkRound + `/>`)
	iconSplit = iconSVG(
		`<rect x="3" y="4.5" width="18" height="15" rx="2" fill="none" ` + inkRound + `/>` +
			`<path d="M12 4.5v15" fill="none" ` + inkRound + `/>`)
	iconAlertMark = iconSVG(
		`<path d="M12 5.2v7.6" fill="none" stroke="#000" stroke-width="3.2" stroke-linecap="round"/>` +
			`<circle cx="12" cy="18.6" r="1.75" fill="#000"/>`)
	iconGitGraph = iconSVG(
		`<circle cx="6.5" cy="5.5" r="2.3" fill="none" ` + inkRound + `/>` +
			`<circle cx="6.5" cy="18.5" r="2.3" fill="#000"/>` +
			`<circle cx="17.5" cy="12" r="2.3" fill="#000"/>` +
			`<path d="M6.5 7.8v8.4" ` + inkRound + `/>` +
			`<path d="M8.8 5.5h4.2a4.5 4.5 0 0 1 4.5 4.2M17.5 14.3a4.2 4.2 0 0 1-4.2 4.2H8.8" fill="none" ` + inkRound + `/>`)
)
