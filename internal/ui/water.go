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

// water draws sound waves in braille dots behind the whole interface.
// Idle, it drifts slowly in Electric blue; busy, it speeds up and brightens towards
// Neon. Springs ease every change, so it never jumps.
type water struct {
	cols, rows int // size in terminal cells; each cell holds 2×4 dots

	t                   float64 // phase of the flow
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
	idleSpeed = 0.6 // radians of flow per second
	busySpeed = 3.2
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

// wave is one sound wave: a thin line oscillating around its own baseline.
type wave struct {
	freq, speed, phase float64
}

var waveSet = []wave{
	{freq: 0.11, speed: 1.0, phase: 0},
	{freq: 0.07, speed: -0.7, phase: 1.7},
	{freq: 0.15, speed: 1.3, phase: 3.1},
	{freq: 0.09, speed: -1.1, phase: 4.4},
}

// waveSpacing is the distance between baselines, in dots (4 per row); maxAmp is the
// loudest swing, busy and at the top of the envelope.
const (
	waveSpacing = 22
	maxAmp      = 8
)

// trace returns where wave i crosses dot column x, its baseline and its amplitude.
// An envelope swells and fades along the line, like a voice on an oscilloscope;
// busy waves are louder.
func (w *water) trace(i int, x float64) (y, base, amp float64) {
	wv := waveSet[i%len(waveSet)]
	t := w.t
	base = float64(i)*waveSpacing + waveSpacing/2
	env := 0.55 + 0.45*math.Sin(x*0.025+t*0.35*wv.speed+wv.phase)
	amp = (4 + 4*w.heat) * env
	y = base + amp*math.Sin(x*wv.freq*(1+0.4*w.heat)-t*wv.speed*2+wv.phase)
	return y, base, amp
}

// braille bit for each dot of a 2×4 cell
var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// resize makes the waves cover the given number of cells.
func (w *water) resize(cols, rows int) {
	w.cols, w.rows = cols, rows
}

// cell returns the dot pattern and colour of one cell, or ok=false if no wave passes.
func (w *water) cell(cx, cy int) (r rune, rgb [3]int, ok bool) {
	var bits rune
	level := 0.0
	top := float64(cy * 4)
	first := int(top/waveSpacing) - 1
	for i := max(0, first); i <= first+2; i++ {
		// Skip waves whose loudest swing can't reach this cell
		if base := float64(i)*waveSpacing + waveSpacing/2; top+3 < base-maxAmp-1 || top > base+maxAmp+1 {
			continue
		}
		for dx := 0; dx < 2; dx++ {
			x := float64(cx*2 + dx)
			// The line between this dot column and the next, so steep parts stay joined
			y0, base, amp := w.trace(i, x)
			y1, _, _ := w.trace(i, x+1)
			lo, hi := math.Min(y0, y1)-0.5, math.Max(y0, y1)+0.5
			for dy := 0; dy < 4; dy++ {
				if y := top + float64(dy); y >= lo && y <= hi {
					bits |= brailleBit[dy][dx]
					if amp > 0 {
						level = (base - y0) / amp // -1 trough, 1 crest
					}
				}
			}
		}
	}
	if bits == 0 {
		return 0, rgb, false
	}
	return 0x2800 + bits, w.color(cx, level), true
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

// minGap is the shortest run of blank cells that shows water; shorter runs are
// spaces inside text.
const minGap = 4

// under draws the water beneath a rendered screen: every blank cell outside the
// panes and tabs shows water, while their insides stay solid black for reading.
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
			if start < 0 || end-start < minGap {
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
				if r, c, ok := w.cell(x, y); ok {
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
			if r == ' ' && !inside {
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
