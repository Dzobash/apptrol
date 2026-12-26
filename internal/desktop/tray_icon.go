package desktop

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// The status tray icon's images (TRAY-04, ADR 0053 §4): the mark at 16, 24 and
// 32 px, with the problem badges drawn over the bottom-right quarter. This
// file has no D-Bus code; the StatusNotifierItem that serves the pixmaps is
// built on top of it later (ADR 0053 §5).

// trayBadge is the tray icon's level: the plain mark, the mark with a warning
// badge or the mark with a problem badge (ADR 0053 §2).
type trayBadge int

const (
	trayBadgeNone trayBadge = iota
	trayBadgeWarning
	trayBadgeProblem
)

// trayPixmap is one entry of the D-Bus IconPixmap type a(iiay): Width and
// Height in pixels and Data holding one straight (NOT premultiplied) ARGB32
// pixel in network byte order — the bytes A, R, G, B — per pixel, row by
// row, so len(Data) is Width*Height*4 (TRAY-04, ADR 0053 §4).
type trayPixmap struct {
	Width, Height int32
	Data          []byte
}

// trayIconPNGs holds the mark's copies next to this file: go:embed cannot
// reach docs/assets/brand/png/ from internal/desktop, and TRAY-04 requires
// the embedded copies to equal the originals byte for byte, which a test in
// tray_icon_test.go checks so the copies cannot drift silently.
//
//go:embed trayicons/apptrol-16.png trayicons/apptrol-24.png trayicons/apptrol-32.png
var trayIconPNGs embed.FS

// trayIconSizes are the served sizes, in the order hosts receive them
// (TRAY-04, ADR 0053 §4).
var trayIconSizes = [...]struct {
	pixels int
	file   string
}{
	{16, "trayicons/apptrol-16.png"},
	{24, "trayicons/apptrol-24.png"},
	{32, "trayicons/apptrol-32.png"},
}

// trayPixmaps returns the mark's pixmaps for the badge's level: 16, 24 and
// 32 px, in that order, each one a fresh byte slice that shares no memory
// with a later result. An unknown badge is an error (TRAY-04, ADR 0053 §4).
func trayPixmaps(badge trayBadge) ([]trayPixmap, error) {
	switch badge {
	case trayBadgeNone, trayBadgeWarning, trayBadgeProblem:
	default:
		return nil, fmt.Errorf("desktop: unknown tray badge %d", int(badge))
	}
	pixmaps := make([]trayPixmap, 0, len(trayIconSizes))
	for _, s := range trayIconSizes {
		encoded, err := trayIconPNGs.ReadFile(s.file)
		if err != nil {
			return nil, fmt.Errorf("desktop: read tray icon %s: %w", s.file, err)
		}
		decoded, err := png.Decode(bytes.NewReader(encoded))
		if err != nil {
			return nil, fmt.Errorf("desktop: decode tray icon %s: %w", s.file, err)
		}
		// image.NRGBA keeps the pixels straight (not premultiplied), as
		// IconPixmap wants them, whatever the PNG's own color type is
		// (TRAY-04, ADR 0053 §4).
		m := image.NewNRGBA(image.Rect(0, 0, s.pixels, s.pixels))
		draw.Draw(m, m.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
		if badge != trayBadgeNone {
			drawTrayBadge(m, badge)
		}
		pixmaps = append(pixmaps, trayPixmap{
			Width:  int32(s.pixels),
			Height: int32(s.pixels),
			Data:   trayARGBytes(m),
		})
	}
	return pixmaps, nil
}

// trayARGBytes lays m out as one IconPixmap blob: per pixel the bytes A, R,
// G, B in network byte order, row by row (TRAY-04, ADR 0053 §4).
func trayARGBytes(m *image.NRGBA) []byte {
	b := m.Bounds()
	data := make([]byte, b.Dx()*b.Dy()*4)
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.NRGBAAt(x, y)
			data[i] = c.A
			data[i+1] = c.R
			data[i+2] = c.G
			data[i+3] = c.B
			i += 4
		}
	}
	return data
}

// Badge palette (TRAY-04, ADR 0053 §4). The badges are fully opaque: a
// half-transparent badge would let the mark's navy blend into its colors.
var (
	trayBadgeLight  = color.NRGBA{R: 0xf0, G: 0xf0, B: 0xf0, A: 0xff} // the rim
	trayBadgeYellow = color.NRGBA{R: 0xff, G: 0xcc, B: 0x00, A: 0xff}
	trayBadgeRed    = color.NRGBA{R: 0xe0, G: 0x1b, B: 0x24, A: 0xff}
	trayBadgeDark   = color.NRGBA{R: 0x1b, G: 0x1b, B: 0x1b, A: 0xff} // the "!"
	trayBadgeWhite  = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff} // the "×"
)

// trayNeighbors is the 8-neighborhood in pixel-center offsets, for the rim
// test below.
var trayNeighbors = [8][2]float64{
	{-1, -1}, {0, -1}, {1, -1},
	{-1, 0}, {1, 0},
	{-1, 1}, {0, 1}, {1, 1},
}

// drawTrayBadge paints the badge over m's bottom-right quarter. The badge
// never leaves that quarter, so every other pixel of the mark stays as it is
// whatever the level is (TRAY-04, ADR 0053 §4). The badge fills the quarter
// and carries a light rim one pixel inside its silhouette, which keeps it
// readable over the mark's dark navy even at 16 px, where the quarter is
// only 8×8 pixels. Warning and Problem differ by shape — a triangle against
// a disc — not only by color, for color-blind users and for the 16 px size
// (TRAY-04, ADR 0053 §4).
func drawTrayBadge(m *image.NRGBA, badge trayBadge) {
	s := m.Bounds().Dx()
	n := s / 2 // the badge square: the icon's bottom-right quarter
	var fill, markColor color.NRGBA
	var shape, mark func(px, py float64) bool
	switch badge {
	case trayBadgeWarning:
		fill, markColor = trayBadgeYellow, trayBadgeDark
		shape, mark = trayTriangle(n), trayExclamation(n)
	case trayBadgeProblem:
		fill, markColor = trayBadgeRed, trayBadgeWhite
		shape, mark = trayCircle(n), trayCross(n)
	}
	for y := s - n; y < s; y++ {
		for x := s - n; x < s; x++ {
			// Pixel-center coordinates within the badge square, so the
			// shape formulas below need no per-pixel rounding decisions.
			px := float64(x-s+n) + 0.5
			py := float64(y-s+n) + 0.5
			switch {
			case !shape(px, py):
				// Outside the badge: keep the mark's pixel.
			case mark(px, py):
				m.SetNRGBA(x, y, markColor)
			case trayOnEdge(shape, px, py):
				m.SetNRGBA(x, y, trayBadgeLight)
			default:
				m.SetNRGBA(x, y, fill)
			}
		}
	}
}

// trayOnEdge reports whether the shape pixel at (px, py) touches a
// non-shape pixel in the 8-neighborhood: that pixel is the badge's light
// rim. A neighbor outside the badge square counts as non-shape, so the rim
// also runs along the quarter's edge.
func trayOnEdge(shape func(px, py float64) bool, px, py float64) bool {
	for _, d := range trayNeighbors {
		if !shape(px+d[0], py+d[1]) {
			return true
		}
	}
	return false
}

// trayTriangle returns the warning badge's silhouette: a triangle with its
// point up, as warning signs are drawn, with 45° sides, as wide at the base
// as the badge square. Triangle against disc is the shape difference the
// levels are told apart by (TRAY-04, ADR 0053 §4).
func trayTriangle(n int) func(px, py float64) bool {
	c := float64(n) / 2
	return func(px, py float64) bool {
		if py < 0.5 || py > float64(n)-0.5 {
			return false // the badge square itself: the rim needs a bottom too
		}
		half := py // the sides rise at 45°, half a pixel pair per row
		if limit := c - 0.5; half > limit {
			half = limit
		}
		return trayAbs(px-c) <= half
	}
}

// trayCircle returns the problem badge's silhouette: a disc as wide as the
// badge square (TRAY-04, ADR 0053 §4).
func trayCircle(n int) func(px, py float64) bool {
	c := float64(n) / 2
	return func(px, py float64) bool {
		dx, dy := px-c, py-c
		return dx*dx+dy*dy <= c*c
	}
}

// trayExclamation returns the warning badge's dark "!": a bar with a dot
// below it, both two pixels wide on the triangle's axis. The bar starts a
// quarter into the badge so it stays off the rim; the gap and the dot grow
// with the badge (TRAY-04, ADR 0053 §4).
func trayExclamation(n int) func(px, py float64) bool {
	c := float64(n) / 2
	barTop := c - 0.5
	barBottom := c + float64(n)/4 - 1.5
	dotTop := c + float64(n)/4 + 0.5
	dotBottom := c + float64(n)/4 + float64(n)/8 - 0.5
	return func(px, py float64) bool {
		return trayAbs(px-c) <= 0.5 &&
			(py >= barTop && py <= barBottom || py >= dotTop && py <= dotBottom)
	}
}

// trayCross returns the problem badge's white "×": the two diagonals through
// the disc's center, one pixel thick, stopping one pixel inside the rim so
// the white never blends into it (TRAY-04, ADR 0053 §4).
func trayCross(n int) func(px, py float64) bool {
	c := float64(n) / 2
	inner := (c - 1) * (c - 1)
	return func(px, py float64) bool {
		dx, dy := px-c, py-c
		return dx*dx+dy*dy <= inner &&
			(trayAbs(dx-dy) <= 0.5 || trayAbs(dx+dy) <= 0.5)
	}
}

// trayAbs is the absolute value of a pixel-center offset; the drawing code
// needs no other math.
func trayAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
