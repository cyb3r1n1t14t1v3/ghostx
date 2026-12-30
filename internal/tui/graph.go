package tui

import (
	"fmt"
	"strings"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/stats"
)

// blockRunes are the btop-style level glyphs, low to high.
const blockRunes = " \u2581\u2582\u2583\u2584\u2585\u2586\u2587\u2588"

// humanBytes formats a byte count as B, KB, MB, GB...
func humanBytes(n int64) string {
	const unit = 1024
	f := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	for i, u := range units {
		if f < unit || i == len(units)-1 {
			return fmt.Sprintf("%.1f%s", f, u)
		}
		f /= unit
	}
	return fmt.Sprintf("%dB", n)
}

// humanRate formats a bytes-per-second rate.
func humanRate(perSec float64) string {
	return humanBytes(int64(perSec)) + "/s"
}

// graphSeries reduces samples into one value per display cell (max within the
// cell's time bucket), right-aligned so the newest value sits at the right edge.
func graphSeries(samples []stats.Sample, width int) (ups, downs []float64) {
	ups = make([]float64, width)
	downs = make([]float64, width)
	if width <= 0 || len(samples) == 0 {
		return ups, downs
	}
	// Place the last `width` samples right-aligned; older samples bucket into
	// earlier cells.
	start := len(samples) - width
	if start < 0 {
		start = 0
	}
	per := float64(len(samples)-start) / float64(width)
	if per < 1 {
		per = 1
	}
	for i, s := range samples[start:] {
		cell := int(float64(i) / per)
		if cell >= width {
			cell = width - 1
		}
		if s.UpRate > ups[cell] {
			ups[cell] = s.UpRate
		}
		if s.DownRate > downs[cell] {
			downs[cell] = s.DownRate
		}
	}
	return ups, downs
}

// graphWidth picks the sparkline cell count for a terminal width: room for
// the arrow/label/rate head and the peak tail, clamped so tiny terminals
// still render something sane.
func graphWidth(termWidth int) int {
	gw := termWidth - 34
	if gw < 4 {
		gw = 4
	}
	if gw > 140 {
		gw = 140
	}
	return gw
}

// seriesMax returns the largest value in a series (0 for empty).
func seriesMax(vals []float64) float64 {
	var max float64
	for _, v := range vals {
		if v > max {
			max = v
		}
	}
	return max
}

// sparkline renders one series as a row of block runes scaled to max.
func sparkline(vals []float64, max float64, style func(string) string) string {
	var b strings.Builder
	for _, v := range vals {
		level := 0
		if max > 0 && v > 0 {
			level = int(v / max * 8)
			if level < 1 {
				level = 1
			}
			if level > 8 {
				level = 8
			}
		}
		b.WriteString(style(string(blockRunes[level])))
	}
	return b.String()
}
