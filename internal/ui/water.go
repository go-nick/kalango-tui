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

// water draws waves in braille dots behind the whole interface: ripples born at the
// centre and spreading outwards, like energy radiating from where kalango works.
// Busy, the waves grow taller; idle, they settle low. Springs ease every change.
//
// Two looks, switched with a key:
//   - ripple: seen from above, lit from the top left, so crests catch light
//   - horizon: the same surface seen at an angle, as lines towards a horizon,
//     where you see the waves rise
type water struct {
	cols, rows int // size in terminal cells; each cell holds 2×4 dots
	mode       waveMode

	t                   float64 // phase of the waves
	speed, speedVel     float64
	heat, heatVel       float64 // 0 = idle: low, blue; 1 = busy: tall, neon
	gold, goldVel       float64 // 1 while an AI drives kalango: the waves turn amber
	speedSpring, heatSp harmonica.Spring

	// The dots of the current frame, 2·cols × 4·rows, with a brightness per dot
	dots  []float64 // 0 = off, otherwise brightness in (0, 1]
	frame float64   // value of t the dots were drawn for
}

type waveMode int

const (
	ripple waveMode = iota
	horizon
)

func (m waveMode) String() string {
	if m == horizon {
		return "horizon"
	}
	return "ripple"
}

// The waves are slow now, so 20 frames a second is smooth enough
const waterFPS = 20

type waterTickMsg struct{}

func newWater(cols, rows int) water {
	return water{
		cols: cols, rows: rows,
		speed:       idleSpeed,
		speedSpring: harmonica.NewSpring(harmonica.FPS(waterFPS), 1.5, 1.0),
		heatSp:      harmonica.NewSpring(harmonica.FPS(waterFPS), 1.5, 1.0),
		frame:       -1,
	}
}

// The waves move slowly either way; height and brightness show the work.
const (
	idleSpeed = 1.2 // radians per second
	busySpeed = 2.0
)

func waterTick() tea.Cmd {
	return tea.Tick(time.Second/waterFPS, func(time.Time) tea.Msg { return waterTickMsg{} })
}

// step advances one frame towards the idle or busy look, in gold while an AI drives.
func (w *water) step(busy, driving bool) {
	speedTarget, heatTarget, goldTarget := idleSpeed, 0.0, 0.0
	if busy {
		speedTarget, heatTarget = busySpeed, 1.0
	}
	if driving {
		goldTarget = 1
	}
	w.speed, w.speedVel = w.speedSpring.Update(w.speed, w.speedVel, speedTarget)
	w.heat, w.heatVel = w.heatSp.Update(w.heat, w.heatVel, heatTarget)
	w.gold, w.goldVel = w.heatSp.Update(w.gold, w.goldVel, goldTarget)
	w.t += w.speed / waterFPS
}

// toggle switches between the two looks.
func (w *water) toggle() {
	w.mode = (w.mode + 1) % 2
	w.frame = -1
}

// resize makes the waves cover the given number of cells.
func (w *water) resize(cols, rows int) {
	w.cols, w.rows = cols, rows
	w.frame = -1
}

// The wave: rings spreading from the centre, fading with distance.
const (
	wavelength = 26.0 // dots between crests
	idleHeight = 0.25 // amplitude, 0..1
	busyHeight = 1.0
)

// height of the surface at distance r (in dots) from the centre, -1..1 at most,
// and its slope.
func (w *water) height(r float64) (h, slope float64) {
	amp := idleHeight + (busyHeight-idleHeight)*w.heat
	k := 2 * math.Pi / wavelength
	fade := math.Exp(-r / 160)
	phase := k*r - w.t
	return amp * fade * math.Sin(phase), amp * fade * k * math.Cos(phase)
}

// draw computes the dots of the current frame.
func (w *water) draw() {
	if w.frame == w.t {
		return
	}
	w.frame = w.t
	n := w.cols * 2 * w.rows * 4
	if cap(w.dots) < n {
		w.dots = make([]float64, n)
	}
	w.dots = w.dots[:n]
	clear(w.dots)
	if w.mode == horizon {
		w.drawHorizon()
	} else {
		w.drawRipple()
	}
}

// 4×4 ordered dithering, so brightness becomes dot density
var bayer = [4][4]float64{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// drawRipple shades the surface from above: faces turned to the light (top left)
// get dots, the brighter the denser; faces turned away stay dark.
func (w *water) drawRipple() {
	width, height := w.cols*2, w.rows*4
	cx, cy := float64(width)/2, float64(height)/2
	lx, ly := -0.6, -0.8 // light from the top left
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			r := math.Hypot(dx, dy)
			if r < 0.5 {
				continue
			}
			_, slope := w.height(r)
			// How much this face points at the light: up to about ±1 busy
			light := -slope * (dx*lx + dy*ly) / r * 4
			threshold := (bayer[y%4][x%4] + 0.5) / 16
			if light > threshold {
				w.dots[y*width+x] = math.Min(1, light)
			}
		}
	}
}

// drawHorizon looks at the surface at an angle: lines of constant depth, closer
// together towards the horizon, lifted by the waves. Nearer lines hide what's
// behind them.
func (w *water) drawHorizon() {
	width, height := w.cols*2, w.rows*4
	horizonY := float64(height) * 0.12
	const lines = 34
	cx := float64(width) / 2
	// Lowest screen row already covered in each column, for hidden lines
	top := make([]float64, width)
	for i := range top {
		top[i] = math.Inf(1)
	}
	lastBase := math.Inf(1)
	for j := 0; j < lines; j++ {
		// Depth from near (bottom of the screen) to far (the horizon)
		z := 1 + float64(j)*0.18
		base := horizonY + (float64(height)-horizonY)/z
		// Far lines crowd together; stop before they merge into a block
		if lastBase-base < 2 {
			break
		}
		lastBase = base
		prevY := math.NaN()
		for x := 0; x < width; x++ {
			// Surface coordinates: wider in the distance; the centre of the
			// ripples sits in the middle of the depth range
			wx := (float64(x) - cx) * z
			wz := (z - 1 - float64(lines)*0.18/2) * 70
			h, _ := w.height(math.Hypot(wx, wz))
			y := base - h*(18/z)
			// Join this column to the last, so steep waves stay one line
			y0, y1 := y, y
			if !math.IsNaN(prevY) {
				y0, y1 = math.Min(y, prevY), math.Max(y, prevY)
			}
			prevY = y
			bright := 0.35 + 0.65/z + 0.3*h
			for sy := int(math.Round(y0)); sy <= int(math.Round(y1)); sy++ {
				if sy < 0 || sy >= height || float64(sy) >= top[x] {
					continue
				}
				w.dots[sy*width+x] = math.Max(0.05, math.Min(1, bright))
			}
			top[x] = math.Min(top[x], y0)
		}
	}
}

// braille bit for each dot of a 2×4 cell
var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// cell returns the dot pattern and colour of one cell, or ok=false if it's empty.
func (w *water) cell(cx, cy int, faint bool) (r rune, rgb [3]int, ok bool) {
	width := w.cols * 2
	var bits rune
	var bright float64
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			x, y := cx*2+dx, cy*4+dy
			if v := w.dots[y*width+x]; v > 0 {
				bits |= brailleBit[dy][dx]
				bright = math.Max(bright, v)
			}
		}
	}
	if bits == 0 {
		return 0, rgb, false
	}
	c := w.color(cx, bright)
	if faint {
		// Behind text: much darker, a soft glow under the words
		c = mixRGB(c, [3]int{}, 0.65)
	}
	return 0x2800 + bits, c, true
}

// color shades a cell from deep to Electric blue by brightness, and when busy
// towards Neon, more so across the screen.
func (w *water) color(cx int, bright float64) [3]int {
	idle := mixRGB(deepBlue, dimBlue, bright)
	across := float64(cx) / float64(max(1, w.cols-1))
	busy := mixRGB(dimBlue, dimNeon, math.Min(1, across*0.6+bright*0.6))
	c := mixRGB(idle, busy, w.heat)
	// An AI driving: the same waves in amber, so the whole screen says so
	amber := mixRGB(deepAmber, dimSolar, math.Min(1, bright+0.3*w.heat))
	return mixRGB(c, amber, math.Max(0, math.Min(1, w.gold)))
}

// The palette, dimmed for a background
var (
	deepBlue  = rgbOf("#061640")
	deepAmber = rgbOf("#2A1E00")
	dimSolar  = rgbOf("#C29E2E") // Solar
	dimBlue   = rgbOf("#1D4BC0") // Electric blue
	dimNeon   = rgbOf("#2BD47F") // Neon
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

// The shortest run of blank cells that shows waves; shorter runs are spaces between
// words. Inside panes it's longer, so a label and its value stay together.
const (
	minGap       = 4
	minGapInside = 8
)

// under draws the waves beneath a rendered screen. Blank cells outside the panes
// show them fully; inside panes they're faint, so the panes look see-through without
// getting in the way of reading. Text always keeps one blank cell around it.
func (w *water) under(screen string) string {
	if w.cols == 0 || w.rows == 0 {
		return screen
	}
	w.draw()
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
			if start < 0 || end-start < gap || y >= w.rows {
				start = -1
				return
			}
			// Leave one blank cell between text and waves
			if start > 0 && !isBorder(plain[start-1]) {
				start++
			}
			if end < len(plain) && !isBorder(plain[end]) {
				end--
			}
			end = min(end, w.cols)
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
