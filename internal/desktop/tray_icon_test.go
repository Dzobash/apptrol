package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// The tray icon's image tests (TRAY-04, ADR 0053 §4). They check the images
// only; the D-Bus item that serves them is in tray.go.

// TestTRAY04_TheEmbeddedPNGsMatchTheBrandOriginals fails when a copy in
// internal/desktop/trayicons drifts from its original in
// docs/assets/brand/png: go:embed cannot reach that folder, so the copies
// are the only way the mark can be built into the binary (TRAY-04, ADR
// 0053 §4).
func TestTRAY04_TheEmbeddedPNGsMatchTheBrandOriginals(t *testing.T) {
	for _, s := range trayIconSizes {
		embedded, err := trayIconPNGs.ReadFile(s.file)
		if err != nil {
			t.Fatalf("read the embedded %s: %v", s.file, err)
		}
		original, err := os.ReadFile(filepath.Join("..", "..", "docs", "assets", "brand", "png", filepath.Base(s.file)))
		if err != nil {
			t.Fatalf("read the brand original: %v", err)
		}
		if !bytes.Equal(embedded, original) {
			t.Errorf("%s differs from its original in docs/assets/brand/png; copy the PNG again (TRAY-04)", s.file)
		}
	}
}

// TestTRAY04_PixmapsComeIn16_24_32Order checks the sizes hosts receive, their
// order and the a(iiay) data length, and that every call returns fresh memory
// (TRAY-04, ADR 0053 §4). The sizes are written out: a size added to or
// removed from the served set fails here, not only in the production table.
func TestTRAY04_PixmapsComeIn16_24_32Order(t *testing.T) {
	for _, img := range []trayImage{trayImageNormal, trayImageWarning, trayImageProblem} {
		pixmaps, err := trayPixmaps(img)
		if err != nil {
			t.Fatalf("image %d: %v", img, err)
		}
		if len(pixmaps) != 3 {
			t.Fatalf("image %d: got %d pixmaps, want 3", img, len(pixmaps))
		}
		for k, want := range []int{16, 24, 32} {
			pm := pixmaps[k]
			if pm.Width != int32(want) || pm.Height != int32(want) {
				t.Errorf("image %d: pixmap %d is %dx%d, want %dx%d", img, k, pm.Width, pm.Height, want, want)
			}
			if got := int(pm.Width) * int(pm.Height) * 4; len(pm.Data) != got {
				t.Errorf("image %d: pixmap %d holds %d bytes, want %d", img, k, len(pm.Data), got)
			}
		}
	}

	// A pixmap must share no memory with a later result: the tray keeps the
	// pixmaps of a level while it already serves the next one.
	first, err := trayPixmaps(trayImageNormal)
	if err != nil {
		t.Fatal(err)
	}
	before := first[0].Data[0]
	first[0].Data[0]++
	again, err := trayPixmaps(trayImageNormal)
	if err != nil {
		t.Fatal(err)
	}
	if again[0].Data[0] != before {
		t.Error("a later result shares memory with an earlier one")
	}
}

// TestTRAY04_EachLevelShowsItsOwnImage pins the level to its image and the
// image to its tile color, both written out here: a swapped Warning and
// Problem image or mapping fails, whatever the drawing does (TRAY-04, ADR
// 0053 §4). The tile color is read as the pixmap's most common one: the
// tile covers the whole square, so where the logo is drawn does not matter.
func TestTRAY04_EachLevelShowsItsOwnImage(t *testing.T) {
	for _, tc := range []struct {
		level TrayLevel
		image trayImage
		tile  color.NRGBA // ADR 0053 §4: the amber tile, the red tile
	}{
		{TrayOK, trayImageNormal, color.NRGBA{}}, // the mark: no tile to check
		{TrayWarning, trayImageWarning, color.NRGBA{A: 0xff, R: 0xff, G: 0xc4, B: 0x00}},
		{TrayProblem, trayImageProblem, color.NRGBA{A: 0xff, R: 0xe0, G: 0x1b, B: 0x24}},
	} {
		if got := tc.level.image(); got != tc.image {
			t.Errorf("%v shows image %d, want %d (TRAY-04)", tc.level, got, tc.image)
		}
		if tc.level == TrayOK {
			continue
		}
		pm := mustTrayPixmaps(t, tc.image)[0] // the 16 px pixmap
		counts := map[color.NRGBA]int{}
		for i := 0; i+3 < len(pm.Data); i += 4 {
			counts[color.NRGBA{A: pm.Data[i], R: pm.Data[i+1], G: pm.Data[i+2], B: pm.Data[i+3]}]++
		}
		var best color.NRGBA
		for c, n := range counts {
			if n > counts[best] {
				best = c
			}
		}
		if best != tc.tile {
			t.Errorf("%v's 16 px image is mostly NRGBA{%02x,%02x,%02x,%02x}, want the level's tile %v (TRAY-04)",
				tc.level, best.A, best.R, best.G, best.B, tc.tile)
		}
	}
}

// trayPixel returns the pixmap's pixel at (x, y) as straight (not
// premultiplied) NRGBA, the way IconPixmap data must hold it (TRAY-04, ADR
// 0053 §4).
func trayPixel(pm trayPixmap, x, y int) color.NRGBA {
	i := (y*int(pm.Width) + x) * 4
	return color.NRGBA{A: pm.Data[i], R: pm.Data[i+1], G: pm.Data[i+2], B: pm.Data[i+3]}
}

// trayStraight returns m's pixel at (x, y) as straight (not premultiplied)
// NRGBA, the way IconPixmap data must hold it (TRAY-04, ADR 0053 §4).
func trayStraight(m image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
}

// TestTRAY04_TheNormalImageIsTheUntouchedMark checks, at all three sizes,
// that the normal image is the brand PNG itself, pixel for pixel and laid
// out as A, R, G, B in network byte order (TRAY-04, ADR 0053 §4).
func TestTRAY04_TheNormalImageIsTheUntouchedMark(t *testing.T) {
	pixmaps, err := trayPixmaps(trayImageNormal)
	if err != nil {
		t.Fatal(err)
	}
	for k, s := range trayIconSizes {
		encoded, err := trayIconPNGs.ReadFile(s.file)
		if err != nil {
			t.Fatalf("read the embedded %s: %v", s.file, err)
		}
		decoded, err := png.Decode(bytes.NewReader(encoded))
		if err != nil {
			t.Fatalf("decode the embedded %s: %v", s.file, err)
		}
		pm := pixmaps[k]
		for y := 0; y < s.pixels; y++ {
			for x := 0; x < s.pixels; x++ {
				c := trayStraight(decoded, x, y)
				want := [4]byte{c.A, c.R, c.G, c.B}
				i := (y*s.pixels + x) * 4
				var got [4]byte
				copy(got[:], pm.Data[i:i+4])
				if got != want {
					t.Errorf("%s: pixel (%d,%d) holds %v, want the PNG's A,R,G,B %v (TRAY-04)", s.file, x, y, got, want)
				}
			}
		}
	}
}

// TestTRAY04_DataIsStraightARGBInNetworkByteOrder proves the encoding bites
// where a premultiplied one would differ: the mark's rounded corners have a
// half-transparent pixel at every size, and its pixmap bytes keep the
// straight color, not the alpha-scaled one (TRAY-04, ADR 0053 §4).
func TestTRAY04_DataIsStraightARGBInNetworkByteOrder(t *testing.T) {
	pixmaps, err := trayPixmaps(trayImageNormal)
	if err != nil {
		t.Fatal(err)
	}
	for k, s := range trayIconSizes {
		encoded, err := trayIconPNGs.ReadFile(s.file)
		if err != nil {
			t.Fatalf("read the embedded %s: %v", s.file, err)
		}
		decoded, err := png.Decode(bytes.NewReader(encoded))
		if err != nil {
			t.Fatalf("decode the embedded %s: %v", s.file, err)
		}
		hx, hy, ok := trayHalfTransparent(decoded)
		if !ok {
			t.Fatalf("%s: no half-transparent pixel to prove the straight encoding", s.file)
		}
		straight := trayStraight(decoded, hx, hy)
		premultiplied, _, _, _ := decoded.At(hx, hy).RGBA()
		if uint8(premultiplied>>8) == straight.R {
			t.Fatalf("%s: the test pixel's premultiplied and straight red are equal; the check cannot bite", s.file)
		}
		pm := pixmaps[k]
		i := (hy*s.pixels + hx) * 4
		if pm.Data[i+1] != straight.R {
			t.Errorf("%s: the half-transparent pixel's red is %02x, premultiplied; want the straight %02x (TRAY-04)", s.file, pm.Data[i+1], straight.R)
		}
	}
}

// trayHalfTransparent returns the coordinates of a pixel of m whose alpha is
// neither fully opaque nor fully transparent and whose straight color is not
// black, so a premultiplied encoding would visibly change its bytes.
func trayHalfTransparent(m image.Image) (x, y int, ok bool) {
	b := m.Bounds()
	for py := b.Min.Y; py < b.Max.Y; py++ {
		for px := b.Min.X; px < b.Max.X; px++ {
			c := trayStraight(m, px, py)
			if c.A > 0 && c.A < 0xff && (c.R > 0 || c.G > 0 || c.B > 0) {
				return px, py, true
			}
		}
	}
	return 0, 0, false
}

// TestTRAY04_TheTileCoversTheIconAndItsCornersAreTransparent checks drawing
// D's tile at every size and in both problem states: the tile covers the
// whole icon — every pixel outside the four rounded corners is fully opaque
// — and the corners are transparent, anti-aliased from fully transparent at
// the icon's corner pixels (TRAY-04, ADR 0053 §4).
func TestTRAY04_TheTileCoversTheIconAndItsCornersAreTransparent(t *testing.T) {
	for _, img := range []trayImage{trayImageWarning, trayImageProblem} {
		pixmaps := mustTrayPixmaps(t, img)
		for k, s := range trayIconSizes {
			pm := pixmaps[k]
			grid := trayTileGrids[s.pixels]
			sharp := 0 // corner pixels with a partial alpha, one per corner at least
			for y := 0; y < s.pixels; y++ {
				for x := 0; x < s.pixels; x++ {
					a := trayPixel(pm, x, y).A
					if !trayInCornerZone(x, y, s.pixels, grid.radius) {
						if a != 0xff {
							t.Errorf("image %d, %d px: pixel (%d,%d) outside the corners has alpha %02x, want ff: the tile must cover the icon (TRAY-04)", img, s.pixels, x, y, a)
						}
						continue
					}
					if a > 0 && a < 0xff {
						sharp++
					}
				}
			}
			if sharp == 0 {
				t.Errorf("image %d, %d px: no anti-aliased corner pixel; the tile's corners are not rounded (TRAY-04)", img, s.pixels)
			}
			for _, c := range [][2]int{{0, 0}, {s.pixels - 1, 0}, {0, s.pixels - 1}, {s.pixels - 1, s.pixels - 1}} {
				if a := trayPixel(pm, c[0], c[1]).A; a != 0 {
					t.Errorf("image %d, %d px: the corner pixel (%d,%d) has alpha %02x, want 0: outside the tile nothing is drawn (TRAY-04)", img, s.pixels, c[0], c[1], a)
				}
			}
		}
	}
}

// trayInCornerZone reports whether the pixel (x, y) is one the tile's corner
// arcs can cut: only such a pixel may carry a partial alpha.
func trayInCornerZone(x, y, s int, r float64) bool {
	far := float64(s) - r
	return (float64(x) < r || float64(x)+1 > far) &&
		(float64(y) < r || float64(y)+1 > far)
}

// TestTRAY04_TheTileAndSignUseTheExactColours checks the served pixels
// against the palette, at every size and in both problem states: the hole
// shows the tile, the sign and the logo carry the ink, and an anti-aliased
// corner pixel keeps the tile's undimmed color under a partial alpha —
// straight ARGB32, not premultiplied (TRAY-04, ADR 0053 §4).
func TestTRAY04_TheTileAndSignUseTheExactColours(t *testing.T) {
	for _, img := range []trayImage{trayImageWarning, trayImageProblem} {
		tile, ink := trayTileWarning, trayInkWarning
		if img == trayImageProblem {
			tile, ink = trayTileProblem, trayInkProblem
		}
		pixmaps := mustTrayPixmaps(t, img)
		for k, s := range trayIconSizes {
			pm := pixmaps[k]
			grid := trayTileGrids[s.pixels]

			// The button frame's hole shows the tile.
			for y := grid.hole.y; y < grid.hole.y+grid.hole.h; y++ {
				for x := grid.hole.x; x < grid.hole.x+grid.hole.w; x++ {
					if c := trayPixel(pm, x, y); c != tile {
						t.Errorf("image %d, %d px: the hole's pixel (%d,%d) is %v, want the tile %v (TRAY-04)", img, s.pixels, x, y, c, tile)
					}
				}
			}

			// The top edge's middle carries the tile's color.
			mid := s.pixels / 2
			if c := trayPixel(pm, mid, 0); c != tile {
				t.Errorf("image %d, %d px: the tile's top-edge pixel is %v, want %v (TRAY-04)", img, s.pixels, c, tile)
			}

			// The sign's center carries the ink: the "!"'s bar for Warning,
			// the "×"'s center for Problem.
			sign := grid.bang[0]
			if img == trayImageProblem {
				sign = trayRect{x: int(grid.cross.cx), y: int(grid.cross.cy), w: 1, h: 1}
			}
			if c := trayPixel(pm, sign.x, sign.y); c != ink {
				t.Errorf("image %d, %d px: the sign's pixel (%d,%d) is %v, want the ink %v (TRAY-04)", img, s.pixels, sign.x, sign.y, c, ink)
			}

			// A rounded corner's partial pixel keeps the tile's undimmed
			// color with a partial alpha: straight, not premultiplied.
			found := false
		corner:
			for _, corner := range [][2]float64{{0, 0}, {float64(s.pixels), 0}, {0, float64(s.pixels)}, {float64(s.pixels), float64(s.pixels)}} {
				for dy := -3; dy <= 3; dy++ {
					for dx := -3; dx <= 3; dx++ {
						x, y := int(corner[0])+dx, int(corner[1])+dy
						if x < 0 || y < 0 || x >= s.pixels || y >= s.pixels {
							continue
						}
						c := trayPixel(pm, x, y)
						if c.A > 0 && c.A < 0xff {
							found = true
							if c.R != tile.R || c.G != tile.G || c.B != tile.B {
								t.Errorf("image %d, %d px: the corner pixel (%d,%d) is %v, premultiplied; want the tile's color %v with alpha %02x (TRAY-04)", img, s.pixels, x, y, c, tile, c.A)
							}
							break corner
						}
					}
				}
			}
			if !found {
				t.Fatalf("image %d, %d px: no partially transparent corner pixel to prove the straight encoding", img, s.pixels)
			}
		}
	}
}

// TestTRAY04_WarningAndProblemDifferByShape compares the signs' ink masks —
// the pixels each level draws in its ink color — not the tiles' colors:
// the two levels must be told apart by shape alone, for color-blind users
// and at 16 px (TRAY-04, ADR 0053 §4). Identical masks would mean the signs
// differ only by color, so each mask must have pixels the other lacks.
func TestTRAY04_WarningAndProblemDifferByShape(t *testing.T) {
	warning := mustTrayPixmaps(t, trayImageWarning)
	problem := mustTrayPixmaps(t, trayImageProblem)
	for k, s := range trayIconSizes {
		warningMask := trayInkMask(warning[k], trayInkWarning)
		problemMask := trayInkMask(problem[k], trayInkProblem)
		if len(warningMask) == 0 || len(problemMask) == 0 {
			t.Fatalf("%d px: a sign drew no ink; nothing was drawn (TRAY-04)", s.pixels)
		}
		var onlyWarning, onlyProblem int
		for p := range warningMask {
			if !problemMask[p] {
				onlyWarning++
			}
		}
		for p := range problemMask {
			if !warningMask[p] {
				onlyProblem++
			}
		}
		if onlyWarning == 0 || onlyProblem == 0 {
			t.Errorf("%d px: the signs' masks are the same; they differ only by color, not by shape (TRAY-04)", s.pixels)
		}
	}
}

// trayInkMask returns the pixels of pm that carry the ink color, as a shape
// mask that ignores the tile.
func trayInkMask(pm trayPixmap, ink color.NRGBA) map[int]bool {
	mask := make(map[int]bool)
	for p := 0; p < len(pm.Data); p += 4 {
		if pm.Data[p] == ink.A && pm.Data[p+1] == ink.R && pm.Data[p+2] == ink.G && pm.Data[p+3] == ink.B {
			mask[p/4] = true
		}
	}
	return mask
}

// TestTRAY04_AnUnknownImageIsAnError keeps an unknown level from silently
// serving the normal image, which would hide a problem (TRAY-04).
func TestTRAY04_AnUnknownImageIsAnError(t *testing.T) {
	for _, img := range []trayImage{-1, 3, 42} {
		pixmaps, err := trayPixmaps(img)
		if err == nil {
			t.Errorf("image %d: want an error for an unknown image", img)
		}
		if pixmaps != nil {
			t.Errorf("image %d: want no pixmaps with the error", img)
		}
	}
}

// mustTrayPixmaps is the tests' trayPixmaps.
func mustTrayPixmaps(t *testing.T, img trayImage) []trayPixmap {
	t.Helper()
	pixmaps, err := trayPixmaps(img)
	if err != nil {
		t.Fatalf("image %d: %v", img, err)
	}
	return pixmaps
}
