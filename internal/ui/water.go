package ui

import (
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/harmonica"
	"github.com/charmbracelet/lipgloss"
)

// water is a field of braille dots flowing like water. Idle, it drifts slowly in
// Electric blue; busy, it speeds up and brightens towards Neon. Springs ease every
// change, so it never jumps.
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

// level is the height of the water at dot (x, y): a few waves crossing each other.
func (w *water) level(x, y float64) float64 {
	t := w.t
	v := math.Sin(x*0.22+t) +
		math.Sin(y*0.45-t*0.7) +
		math.Sin((x+y)*0.16+t*0.5) +
		math.Sin(math.Hypot(x-float64(w.cols), y-float64(w.rows)*2)*0.28-t*1.3)
	return v / 4
}

// braille bit for each dot of a 2×4 cell
var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

func (w *water) View() string {
	var b strings.Builder
	for cy := 0; cy < w.rows; cy++ {
		for cx := 0; cx < w.cols; cx++ {
			var bits rune
			sum := 0.0
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					v := w.level(float64(cx*2+dx), float64(cy*4+dy))
					sum += v
					// Busy water is fuller
					if v > 0.35-0.2*w.heat {
						bits |= brailleBit[dy][dx]
					}
				}
			}
			if bits == 0 {
				b.WriteString(" ")
				continue
			}
			b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(w.color(cx, sum/8))).Render(string(0x2800 + bits)))
		}
		if cy < w.rows-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// color shades a cell: deep blue in the troughs, Electric blue on the crests, and
// when busy a gradient across the field towards Neon.
func (w *water) color(cx int, level float64) string {
	depth := (level + 1) / 2 // 0..1
	idle := mix("#0B2A7A", "#2E6BFF", depth)
	across := float64(cx) / float64(max(1, w.cols-1))
	busy := mix("#2E6BFF", "#3DFF9A", math.Min(1, across*0.6+depth*0.6))
	return mix(idle, busy, w.heat)
}
