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
// 32 px, and, for the two problem states, drawing D, "logo + sign": a full
// rounded tile with the simplified logo and the level's sign. This file has
// no D-Bus code; the StatusNotifierItem that serves the pixmaps is built on
// top of it later (ADR 0053 §5).

// trayImage is the tray icon's image: the plain mark, the warning tile or
// the problem tile (ADR 0053 §2, §4).
type trayImage int

const (
	trayImageNormal trayImage = iota
	trayImageWarning
	trayImageProblem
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

// trayPixmaps returns the icon's pixmaps for the image's level: 16, 24 and
// 32 px, in that order, each one a fresh byte slice that shares no memory
// with a later result. An unknown image is an error (TRAY-04, ADR 0053 §4).
func trayPixmaps(img trayImage) ([]trayPixmap, error) {
	switch img {
	case trayImageNormal, trayImageWarning, trayImageProblem:
	default:
		return nil, fmt.Errorf("desktop: unknown tray image %d", int(img))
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
		if img != trayImageNormal {
			grid, ok := trayTileGrids[s.pixels]
			if !ok {
				return nil, fmt.Errorf("desktop: no tile drawing for %d px", s.pixels)
			}
			drawTrayTile(m, img, grid)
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

// Tile palette (TRAY-04, ADR 0053 §4): the tile's color and the color of
// everything drawn on it, straight (not premultiplied) NRGBA, as IconPixmap
// wants. The tile and its drawing are fully opaque; only the anti-aliased
// corners carry a partial alpha, with the tile's undimmed color.
var (
	trayTileWarning = color.NRGBA{R: 0xff, G: 0xc4, B: 0x00, A: 0xff}
	trayTileProblem = color.NRGBA{R: 0xe0, G: 0x1b, B: 0x24, A: 0xff}
	trayInkWarning  = color.NRGBA{R: 0x1b, G: 0x1b, B: 0x1e, A: 0xff}
	trayInkProblem  = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
)

// trayRect is a whole-pixel rectangle of the drawing: the pixels
// [x, x+w) x [y, y+h). Every straight part of the tile sits on whole
// pixels, so no straight edge is anti-aliased (TRAY-04, ADR 0053 §4).
type trayRect struct{ x, y, w, h int }

// covers reports whether the pixel (px, py) is one of r's pixels.
func (r trayRect) covers(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

// trayCross is the problem tile's "×": the two diagonal bands of weight
// band around the center (cx, cy), clipped to square. Pixel centers at
// half-pixel offsets make the bands land on whole pixels symmetrically, so
// every arm has the same weight along its whole length (TRAY-04, ADR
// 0053 §4).
type trayCross struct {
	square trayRect
	cx, cy float64
	band   float64
}

// covers reports whether the pixel (px, py) is one of the "×"'s pixels.
func (c trayCross) covers(px, py int) bool {
	if !c.square.covers(px, py) {
		return false
	}
	dx := float64(px) + 0.5 - c.cx
	dy := float64(py) + 0.5 - c.cy
	return trayAbs(dx-dy) <= c.band || trayAbs(dx+dy) <= c.band
}

// trayTileGrid is drawing D at one size (TRAY-04, ADR 0053 §4): the tile's
// corner radius, the logo's shared parts — the button frame with its hole,
// which shows the tile, and the first slider under the button — the second
// slider with its knob and the "!" (Warning), and the "×" (Problem).
type trayTileGrid struct {
	radius float64
	frame  trayRect
	hole   trayRect
	slider trayRect
	arm    trayRect
	knob   trayRect
	bang   [2]trayRect // the "!"'s bar and dot
	cross  trayCross
}

// trayTileGrids holds drawing D at the three served sizes (TRAY-04, ADR
// 0053 §4). The 16 px grid is the owner's chosen drawing (2026-12-26); 32 px
// is its exact double; 24 px is the same drawing at 1.5x, with every part
// snapped to whole pixels — edges that would fall between pixels move
// outward, and the first slider keeps the button frame's axis — so all
// straight edges stay sharp.
var trayTileGrids = map[int]trayTileGrid{
	16: {
		radius: 3.5,
		frame:  trayRect{2, 2, 3, 3},
		hole:   trayRect{3, 3, 1, 1},
		slider: trayRect{3, 6, 1, 8},
		arm:    trayRect{7, 2, 1, 12},
		knob:   trayRect{6, 8, 3, 3},
		bang:   [2]trayRect{{11, 2, 3, 8}, {11, 11, 3, 3}},
		cross:  trayCross{square: trayRect{7, 5, 7, 7}, cx: 10.5, cy: 8.5, band: 1},
	},
	24: {
		radius: 5.25,
		frame:  trayRect{3, 3, 5, 5},
		hole:   trayRect{5, 5, 1, 1},
		slider: trayRect{5, 9, 1, 12},
		arm:    trayRect{11, 3, 1, 18},
		knob:   trayRect{9, 12, 5, 5},
		bang:   [2]trayRect{{17, 3, 4, 12}, {17, 17, 4, 4}},
		cross:  trayCross{square: trayRect{11, 8, 10, 10}, cx: 16, cy: 13, band: 2},
	},
	32: {
		radius: 7,
		frame:  trayRect{4, 4, 6, 6},
		hole:   trayRect{6, 6, 2, 2},
		slider: trayRect{6, 12, 2, 16},
		arm:    trayRect{14, 4, 2, 24},
		knob:   trayRect{12, 16, 6, 6},
		bang:   [2]trayRect{{22, 4, 6, 16}, {22, 22, 6, 6}},
		cross:  trayCross{square: trayRect{14, 10, 14, 14}, cx: 21, cy: 17, band: 3},
	},
}

// trayTileSampleEdges is the number of samples per axis with which a
// pixel's tile coverage is measured; 4x4 samples give the anti-aliased
// corners 16 alpha steps, and whole pixels score exactly full or empty.
const trayTileSamples = 4

// drawTrayTile paints drawing D over the whole of m: a full rounded tile
// with the simplified logo and the level's sign, replacing the mark
// entirely. Outside the tile's rounded corners nothing is drawn — the
// pixels stay transparent — and anti-aliasing touches only those corners:
// every logo part and sign is a whole-pixel shape. Warning and Problem
// differ by shape — the "!" with the second slider against the "×" — not
// only by color, for color-blind users and for the 16 px size (TRAY-04,
// ADR 0053 §4).
func drawTrayTile(m *image.NRGBA, img trayImage, grid trayTileGrid) {
	s := m.Bounds().Dx()
	tile, ink := trayTileWarning, trayInkWarning
	if img == trayImageProblem {
		tile, ink = trayTileProblem, trayInkProblem
	}
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			switch {
			case trayTileInk(grid, img, x, y):
				m.SetNRGBA(x, y, ink)
			default:
				// The tile, anti-aliased on its corners and transparent
				// outside them; straight (not premultiplied), so a corner
				// pixel carries its undimmed color with a partial alpha.
				m.SetNRGBA(x, y, color.NRGBA{
					R: tile.R, G: tile.G, B: tile.B,
					A: trayTileCoverage(x, y, s, grid.radius),
				})
			}
		}
	}
}

// trayTileInk reports whether the pixel (x, y) carries the sign's ink: one
// of the logo's parts or the level's sign, all drawn in the ink color
// over the tile. The button frame's hole shows the tile (TRAY-04, ADR
// 0053 §4).
func trayTileInk(grid trayTileGrid, img trayImage, x, y int) bool {
	if grid.frame.covers(x, y) && !grid.hole.covers(x, y) {
		return true
	}
	if grid.slider.covers(x, y) {
		return true
	}
	if img == trayImageWarning {
		return grid.arm.covers(x, y) || grid.knob.covers(x, y) ||
			grid.bang[0].covers(x, y) || grid.bang[1].covers(x, y)
	}
	return grid.cross.covers(x, y)
}

// trayTileCoverage returns the fraction of the pixel (x, y) covered by the
// tile: the s x s square with rounded corners of radius r, measured on
// trayTileSamples x trayTileSamples points per pixel. Only the corners cut
// a pixel partially; every straight edge runs between pixels, so those
// pixels score exactly full or empty and stay sharp (TRAY-04, ADR 0053 §4).
func trayTileCoverage(x, y, s int, r float64) uint8 {
	inside := 0
	for j := 0; j < trayTileSamples; j++ {
		for i := 0; i < trayTileSamples; i++ {
			px := float64(x) + (float64(i)+0.5)/trayTileSamples
			py := float64(y) + (float64(j)+0.5)/trayTileSamples
			if trayInsideTile(px, py, s, r) {
				inside++
			}
		}
	}
	return uint8(inside * 255 / (trayTileSamples * trayTileSamples))
}

// trayInsideTile reports whether the point (px, py) lies in the tile: the
// s x s square with the corners rounded at radius r. A point in the
// square's straight zone is always inside; one in a corner is inside when
// it is within r of that corner's arc center.
func trayInsideTile(px, py float64, s int, r float64) bool {
	far := float64(s) - r
	dx, dy := 0.0, 0.0
	if px < r {
		dx = r - px
	} else if px > far {
		dx = px - far
	}
	if py < r {
		dy = r - py
	} else if py > far {
		dy = py - far
	}
	return dx*dx+dy*dy <= r*r
}

// trayAbs is the absolute value of a pixel-center offset; the drawing code
// needs no other math.
func trayAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
