package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/harmonica"
	"github.com/charmbracelet/x/ansi"
)

// water draws ripples in braille dots behind the whole interface: rings born at the
// centre of the screen and spreading to the edges, like energy radiating out. Idle,
// they're sparse, slow and Electric blue; busy, they come closer together, faster
// and brighter towards Neon. Springs ease every change, so it never jumps.
type water struct {
	cols, rows int // size in terminal cells; each cell holds 2×4 dots

	t                   float64 // how far the rings have travelled, in dots
	speed, speedVel     float64
	heat, heatVel       float64 // 0 = idle blue, 1 = busy neon
	speedSpring, heatSp harmonica.Spring
}

const waterFPS = 30

type waterTickMsg struct{}

func newWater(cols, rows int) water {
	return water{
		cols: cols, rows: rows,
		speed:       idleSpeed,
		speedSpring: harmonica.NewSpring(harmonica.FPS(waterFPS), 2.0, 1.0),
		heatSp:      harmonica.NewSpring(harmonica.FPS(waterFPS), 2.5, 1.0),
	}
}

const (
	idleSpeed = 6.0 // dots per second the rings travel
	busySpeed = 30.0
)

func waterTick() tea.Cmd {
	return tea.Tick(time.Second/waterFPS, func(time.Time) tea.Msg { return waterTickMsg{} })
}

// step advances one frame towards the idle or busy look.
func (w *water) step(busy bool) {
	speedTarget, heatTarget := idleSpeed, 0.0
	if busy {
		speedTarget, heatTarget = busySpeed, 1.0
	}
	w.speed, w.speedVel = w.speedSpring.Update(w.speed, w.speedVel, speedTarget)
	w.heat, w.heatVel = w.heatSp.Update(w.heat, w.heatVel, heatTarget)
	w.t += w.speed / waterFPS
}

// Ring spacing in dots: wide apart when idle, close together when busy.
const (
	idleSpacing = 20.0
	busySpacing = 9.0
	ringWidth   = 1.6 // thickness of a ring, in dots
)

// braille bit for each dot of a 2×4 cell
var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// resize makes the ripples cover the given number of cells.
func (w *water) resize(cols, rows int) {
	w.cols, w.rows = cols, rows
}

// cell returns the dot pattern and colour of one cell, or ok=false if no ring passes.
// Braille dots are about square (2 per cell wide, 4 per cell tall), so rings in dot
// space look round on screen.
func (w *water) cell(cx, cy int, faint bool) (r rune, rgb [3]int, ok bool) {
	centreX, centreY := float64(w.cols), float64(w.rows)*2
	maxR := math.Hypot(centreX, centreY)
	spacing := idleSpacing + (busySpacing-idleSpacing)*w.heat
	var bits rune
	var near float64
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			d := math.Hypot(float64(cx*2+dx)-centreX, float64(cy*4+dy)-centreY)
			// Position within the current ring: 0 on the ring's front edge
			phase := math.Mod(d-w.t, spacing)
			if phase < 0 {
				phase += spacing
			}
			if phase < ringWidth {
				bits |= brailleBit[dy][dx]
				near = 1 - d/maxR // 1 at the centre, 0 at the far corners
			}
		}
	}
	if bits == 0 {
		return 0, rgb, false
	}
	c := w.color(cx, near*2-1)
	if faint {
		// Behind text: much darker, so it reads as a soft glow under the words
		c = mixRGB(c, [3]int{}, 0.65)
	}
	return 0x2800 + bits, c, true
}

// color shades a cell: deep blue in the troughs, Electric blue on the crests, and
// when busy a gradient across the field towards Neon. Behind the interface it stays
// dim, so text on top remains easy to read.
func (w *water) color(cx int, level float64) [3]int {
	depth := (level + 1) / 2 // 0..1
	idle := mixRGB(deepBlue, dimBlue, depth)
	across := float64(cx) / float64(max(1, w.cols-1))
	busy := mixRGB(dimBlue, dimNeon, math.Min(1, across*0.7+depth*0.5))
	return mixRGB(idle, busy, w.heat)
}

// The palette, dimmed for a background
var (
	deepBlue = rgbOf("#061640")
	dimBlue  = rgbOf("#1D4BC0") // Electric blue
	dimNeon  = rgbOf("#2BD47F") // Neon
)

func rgbOf(hex string) [3]int {
	var c [3]int
	fmt.Sscanf(hex, "#%02x%02x%02x", &c[0], &c[1], &c[2])
	return c
}

func mixRGB(a, b [3]int, t float64) [3]int {
	var c [3]int
	for i := range c {
		c[i] = a[i] + int(float64(b[i]-a[i])*t)
	}
	return c
}

// isBorder reports the box-drawing characters that open or close a pane on a row.
func isBorder(r rune) bool {
	switch r {
	case '│', '╭', '╮', '╰', '╯':
		return true
	}
	return false
}

// The shortest run of blank cells that shows ripples; shorter runs are spaces between
// words. Inside panes it's longer, so a label and its value stay together.
const (
	minGap       = 4
	minGapInside = 8
)

// under draws the ripples beneath a rendered screen. Blank cells outside the panes
// show them fully; inside panes they're faint, so the panes look see-through without
// getting in the way of reading. Text always keeps one blank cell around it.
func (w *water) under(screen string) string {
	lines := strings.Split(screen, "\n")
	var out strings.Builder
	for y, line := range lines {
		plain := []rune(ansi.Strip(line))
		inside := false
		start := -1 // first cell of the current run of see-through cells
		prev := 0   // cells of the line already written
		flush := func(end int) {
			// Short gaps are spaces between words: keep the text whole
			gap := minGap
			if inside {
				gap = minGapInside
			}
			if start < 0 || end-start < gap {
				start = -1
				return
			}
			// Leave one blank cell between text and water
			if start > 0 && !isBorder(plain[start-1]) {
				start++
			}
			if end < len(plain) && !isBorder(plain[end]) {
				end--
			}
			out.WriteString(ansi.Cut(line, prev, start))
			for x := start; x < end; x++ {
				if r, c, ok := w.cell(x, y, inside); ok {
					out.WriteString("\x1b[38;2;")
					out.WriteString(strconv.Itoa(c[0]))
					out.WriteByte(';')
					out.WriteString(strconv.Itoa(c[1]))
					out.WriteByte(';')
					out.WriteString(strconv.Itoa(c[2]))
					out.WriteString(";48;2;0;0;0m")
					out.WriteRune(r)
				} else {
					out.WriteString("\x1b[48;2;0;0;0m ")
				}
			}
			out.WriteString("\x1b[0m")
			prev, start = end, -1
		}
		for x, r := range plain {
			if isBorder(r) {
				flush(x)
				inside = !inside
				continue
			}
			if r == ' ' {
				if start < 0 {
					start = x
				}
				continue
			}
			flush(x)
		}
		flush(len(plain))
		out.WriteString(ansi.Cut(line, prev, len(plain)))
		if y < len(lines)-1 {
			out.WriteString("\n")
		}
	}
	return out.String()
}
