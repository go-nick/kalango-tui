package ui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// kalango palette
var (
	black   = lipgloss.Color("#000000")
	neon    = lipgloss.Color("#3DFF9A")
	blue    = lipgloss.Color("#2E6BFF")
	solar   = lipgloss.Color("#FFD23F")
	text    = lipgloss.Color("#E6F1EC")
	muted   = lipgloss.Color("#7A8C85")
	sunk    = lipgloss.Color("#3A4A44")
	gradTop = "#3DFF9A"
	gradEnd = "#2E6BFF"
)

var (
	appStyle = lipgloss.NewStyle().Background(black).Foreground(text)

	subtitleStyle = lipgloss.NewStyle().Foreground(muted).Italic(true)

	tabStyle = lipgloss.NewStyle().
			Foreground(muted).
			Padding(0, 2).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(sunk)

	activeTabStyle = tabStyle.
			Foreground(black).
			Background(neon).
			Bold(true).
			BorderForeground(neon)

	paneStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(sunk).
			Padding(0, 1)

	focusedPaneStyle = paneStyle.BorderForeground(neon)

	labelStyle   = lipgloss.NewStyle().Foreground(muted).Width(12)
	valueStyle   = lipgloss.NewStyle().Foreground(text)
	titleStyle   = lipgloss.NewStyle().Foreground(neon).Bold(true)
	reasonStyle  = lipgloss.NewStyle().Foreground(solar)
	helpStyle    = lipgloss.NewStyle().Foreground(muted)
	keyStyle     = lipgloss.NewStyle().Foreground(neon).Bold(true)
	errorStyle   = lipgloss.NewStyle().Foreground(solar).Bold(true)
	countStyle   = lipgloss.NewStyle().Foreground(blue)
	selNameStyle = lipgloss.NewStyle().Foreground(neon).Bold(true)
	nameStyle    = lipgloss.NewStyle().Foreground(text)
	verStyle     = lipgloss.NewStyle().Foreground(muted)
	barStyle     = lipgloss.NewStyle().Foreground(neon)
	okStyle      = lipgloss.NewStyle().Foreground(neon)
	updateStyle  = lipgloss.NewStyle().Foreground(solar)
)

// gradient colours each rune of s from the neon to the electric blue.
func gradient(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	out := ""
	for i, r := range runes {
		t := 0.0
		if len(runes) > 1 {
			t = float64(i) / float64(len(runes)-1)
		}
		out += lipgloss.NewStyle().Foreground(lipgloss.Color(mix(gradTop, gradEnd, t))).Bold(true).Render(string(r))
	}
	return out
}

func mix(a, b string, t float64) string {
	var pa, pb [3]int
	fmt.Sscanf(a, "#%02x%02x%02x", &pa[0], &pa[1], &pa[2])
	fmt.Sscanf(b, "#%02x%02x%02x", &pb[0], &pb[1], &pb[2])
	var c [3]int
	for i := range c {
		c[i] = pa[i] + int(float64(pb[i]-pa[i])*t)
	}
	return fmt.Sprintf("#%02X%02X%02X", c[0], c[1], c[2])
}
