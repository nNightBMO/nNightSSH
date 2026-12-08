package tui

import "github.com/charmbracelet/lipgloss"

// Shared styles for all screens.
var (
	colorAccent = lipgloss.AdaptiveColor{Light: "63", Dark: "135"}
	colorFg     = lipgloss.AdaptiveColor{Light: "235", Dark: "252"}
	colorDim    = lipgloss.AdaptiveColor{Light: "245", Dark: "240"}
	colorOK     = lipgloss.AdaptiveColor{Light: "28", Dark: "78"}
	colorErr    = lipgloss.AdaptiveColor{Light: "160", Dark: "203"}
	colorWarn   = lipgloss.AdaptiveColor{Light: "166", Dark: "214"}
	colorBorder = lipgloss.AdaptiveColor{Light: "238", Dark: "236"}
	colorSelBg  = lipgloss.AdaptiveColor{Light: "254", Dark: "237"}
	colorHeader = lipgloss.AdaptiveColor{Light: "63", Dark: "135"}

	styleTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorHeader)

	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorFg).
			Padding(0, 1)

	styleDim = lipgloss.NewStyle().Foreground(colorDim)

	styleStatus = lipgloss.NewStyle().Foreground(colorAccent)

	styleErr = lipgloss.NewStyle().Foreground(colorErr)

	styleOK = lipgloss.NewStyle().Foreground(colorOK)

	styleBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	styleKey = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)

	styleValue = lipgloss.NewStyle().Foreground(colorFg)

	styleHelpKey = lipgloss.NewStyle().Foreground(colorAccent)

	styleHelpDesc = lipgloss.NewStyle().Foreground(colorDim)

	styleSelected = lipgloss.NewStyle().
			Foreground(colorFg).
			Background(colorSelBg).
			Bold(true)

	// Frame: the tab bar of windows on top, the button row of the active
	// window's actions at the bottom, rules in between.
	styleTab = lipgloss.NewStyle().Foreground(colorDim)

	styleTabActive = lipgloss.NewStyle().
			Foreground(colorAccent).
			Background(colorSelBg).
			Bold(true).
			Padding(0, 1)

	styleSep = lipgloss.NewStyle().Foreground(colorBorder)

	styleChip = lipgloss.NewStyle().
			Foreground(colorFg).
			Background(colorSelBg).
			Padding(0, 1)

	styleChipFirst = lipgloss.NewStyle().
			Foreground(colorFg).
			Background(colorAccent).
			Bold(true).
			Padding(0, 1)
)

// header renders the top bar: screen title on the left, nssh version right.
func header(title, version string, width int) string {
	if width <= 0 {
		width = 80
	}
	left := styleHeader.Render(title)
	right := styleDim.Render("nNightSSH " + version)
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return left + " " + right
	}
	return left + repeat(" ", gap) + right
}

func repeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
