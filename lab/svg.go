package lab

import (
	"fmt"
	"io"
	"math"
	"strings"
)

// Series is one line on a chart.
type Series struct {
	Name   string
	Color  string
	Dashed bool
	X, Y   []float64
}

// Chart is a line chart drawn as a standalone SVG.
type Chart struct {
	Title, XLabel, YLabel string
	Series                []Series
}

func niceMax(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*p >= v {
			return m * p
		}
	}
	return 10 * p
}

func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// WriteSVG draws the chart at 640 by 360.
func (c Chart) WriteSVG(w io.Writer) error {
	const W, H, L, R, T, B = 640.0, 360.0, 62.0, 170.0, 46.0, 52.0
	var xmax, ymax float64
	for _, s := range c.Series {
		for i := range s.X {
			xmax = math.Max(xmax, s.X[i])
			ymax = math.Max(ymax, s.Y[i])
		}
	}
	xmax, ymax = niceMax(xmax), niceMax(ymax*1.05)
	px := func(x float64) float64 { return L + (W-L-R)*x/xmax }
	py := func(y float64) float64 { return H - B - (H-T-B)*y/ymax }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" width="%g" height="%g" font-family="Georgia, 'Times New Roman', serif" font-size="12">`+"\n", W, H, W, H)
	fmt.Fprintf(&b, `<rect width="%g" height="%g" fill="#f6f1e7"/>`+"\n", W, H)
	fmt.Fprintf(&b, `<text x="%g" y="26" font-size="15" fill="#1d2a3a">%s</text>`+"\n", L, esc(c.Title))
	for i := 0; i <= 5; i++ {
		y := ymax * float64(i) / 5
		fmt.Fprintf(&b, `<line x1="%g" x2="%g" y1="%.1f" y2="%.1f" stroke="#d9cfbd" stroke-width="1"/>`+"\n", L, W-R, py(y), py(y))
		fmt.Fprintf(&b, `<text x="%g" y="%.1f" text-anchor="end" fill="#5a6472">%s</text>`+"\n", L-6, py(y)+4, num(y))
	}
	for i := 0; i <= 5; i++ {
		x := xmax * float64(i) / 5
		fmt.Fprintf(&b, `<text x="%.1f" y="%g" text-anchor="middle" fill="#5a6472">%s</text>`+"\n", px(x), H-B+18, num(x))
	}
	fmt.Fprintf(&b, `<line x1="%g" x2="%g" y1="%g" y2="%g" stroke="#1d2a3a"/>`+"\n", L, W-R, H-B, H-B)
	fmt.Fprintf(&b, `<text x="%g" y="%g" text-anchor="middle" fill="#1d2a3a">%s</text>`+"\n", (L+W-R)/2, H-12, esc(c.XLabel))
	fmt.Fprintf(&b, `<text transform="translate(16 %g) rotate(-90)" text-anchor="middle" fill="#1d2a3a">%s</text>`+"\n", (T+H-B)/2, esc(c.YLabel))
	for k, s := range c.Series {
		var pts []string
		for i := range s.X {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", px(s.X[i]), py(s.Y[i])))
		}
		dash := ""
		if s.Dashed {
			dash = ` stroke-dasharray="6 4"`
		}
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2.2"%s points="%s"/>`+"\n", s.Color, dash, strings.Join(pts, " "))
		for i := range s.X {
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="2.6" fill="%s"/>`+"\n", px(s.X[i]), py(s.Y[i]), s.Color)
		}
		ly := T + 10 + float64(k)*22
		fmt.Fprintf(&b, `<line x1="%g" x2="%g" y1="%g" y2="%g" stroke="%s" stroke-width="2.2"%s/>`+"\n", W-R+16, W-R+40, ly, ly, s.Color, dash)
		fmt.Fprintf(&b, `<text x="%g" y="%g" fill="#1d2a3a">%s</text>`+"\n", W-R+46, ly+4, esc(s.Name))
	}
	b.WriteString("</svg>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func num(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%d", int(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// Pick returns the rows matching a mode, jitter and loss, in RTT order.
func Pick(rows []Row, mode string, jitter, loss int) []Row {
	var out []Row
	for _, r := range rows {
		if r.Mode == mode && r.JitterMs == jitter && r.LossPct == loss {
			out = append(out, r)
		}
	}
	return out
}

// Line builds a series from rows.
func Line(name, color string, dashed bool, rows []Row, y func(Row) float64) Series {
	s := Series{Name: name, Color: color, Dashed: dashed}
	for _, r := range rows {
		s.X = append(s.X, float64(r.RTTms))
		s.Y = append(s.Y, y(r))
	}
	return s
}
