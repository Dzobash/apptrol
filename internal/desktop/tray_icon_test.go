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
// only: the D-Bus item that serves them is a later part of #346.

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
// (TRAY-04, ADR 0053 §4).
func TestTRAY04_PixmapsComeIn16_24_32Order(t *testing.T) {
	for _, badge := range []trayBadge{trayBadgeNone, trayBadgeWarning, trayBadgeProblem} {
		pixmaps, err := trayPixmaps(badge)
		if err != nil {
			t.Fatalf("badge %d: %v", badge, err)
		}
		if len(pixmaps) != len(trayIconSizes) {
			t.Fatalf("badge %d: got %d pixmaps, want %d", badge, len(pixmaps), len(trayIconSizes))
		}
		for k, s := range trayIconSizes {
			pm := pixmaps[k]
			if pm.Width != int32(s.pixels) || pm.Height != int32(s.pixels) {
				t.Errorf("badge %d: pixmap %d is %dx%d, want %dx%d", badge, k, pm.Width, pm.Height, s.pixels, s.pixels)
			}
			if want := int(pm.Width) * int(pm.Height) * 4; len(pm.Data) != want {
				t.Errorf("badge %d: pixmap %d holds %d bytes, want %d", badge, k, len(pm.Data), want)
			}
		}
	}

	// A pixmap must share no memory with a later result: the tray keeps the
	// pixmaps of a level while it already serves the next one.
	first, err := trayPixmaps(trayBadgeNone)
	if err != nil {
		t.Fatal(err)
	}
	before := first[0].Data[0]
	first[0].Data[0]++
	again, err := trayPixmaps(trayBadgeNone)
	if err != nil {
		t.Fatal(err)
	}
	if again[0].Data[0] != before {
		t.Error("a later result shares memory with an earlier one")
	}
}

// trayStraight returns m's pixel at (x, y) as straight (not premultiplied)
// NRGBA, the way IconPixmap data must hold it (TRAY-04, ADR 0053 §4).
func trayStraight(m image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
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

// TestTRAY04_DataIsStraightARGBInNetworkByteOrder checks the pixmap bytes
// against the decoded PNG: per pixel the bytes A, R, G, B in network byte
// order, straight and not premultiplied (TRAY-04, ADR 0053 §4). The check
// bites on a half-transparent pixel, where a premultiplied conversion would
// scale the color channels down with the alpha.
func TestTRAY04_DataIsStraightARGBInNetworkByteOrder(t *testing.T) {
	pixmaps, err := trayPixmaps(trayBadgeNone)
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
				i := (y*s.pixels + x) * 4
				want := [4]byte{c.A, c.R, c.G, c.B}
				var got [4]byte
				copy(got[:], pm.Data[i:i+4])
				if got != want {
					t.Errorf("%s: pixel (%d,%d) holds %v, want A,R,G,B %v (TRAY-04)", s.file, x, y, got, want)
				}
			}
		}

		// The explicit half-transparent proof: the mark's rounded corners
		// have such pixels in every size.
		hx, hy, ok := trayHalfTransparent(decoded)
		if !ok {
			t.Fatalf("%s: no half-transparent pixel to prove the straight encoding", s.file)
		}
		straight := trayStraight(decoded, hx, hy)
		premultiplied, _, _, _ := decoded.At(hx, hy).RGBA()
		if uint8(premultiplied>>8) == straight.R {
			t.Fatalf("%s: the test pixel's premultiplied and straight red are equal; the check cannot bite", s.file)
		}
		i := (hy*s.pixels + hx) * 4
		if pm.Data[i+1] != straight.R {
			t.Errorf("%s: the half-transparent pixel's red is %02x, premultiplied; want the straight %02x (TRAY-04)", s.file, pm.Data[i+1], straight.R)
		}
	}
}

// TestTRAY04_TheBadgeStaysInsideTheBottomRightQuarter checks that drawing a
// badge changes only the mark's bottom-right quarter, so the icon itself is
// recognizable at every level (TRAY-04, ADR 0053 §4).
func TestTRAY04_TheBadgeStaysInsideTheBottomRightQuarter(t *testing.T) {
	plain, err := trayPixmaps(trayBadgeNone)
	if err != nil {
		t.Fatal(err)
	}
	badged := map[trayBadge][]trayPixmap{
		trayBadgeWarning: mustTrayPixmaps(t, trayBadgeWarning),
		trayBadgeProblem: mustTrayPixmaps(t, trayBadgeProblem),
	}
	for k, s := range trayIconSizes {
		for badge, pixmaps := range badged {
			for y := 0; y < s.pixels; y++ {
				for x := 0; x < s.pixels; x++ {
					if x >= s.pixels/2 && y >= s.pixels/2 {
						continue // the badge's quarter
					}
					i := (y*s.pixels + x) * 4
					if !bytes.Equal(plain[k].Data[i:i+4], pixmaps[k].Data[i:i+4]) {
						t.Errorf("%d px, badge %d: pixel (%d,%d) outside the quarter changed (TRAY-04)", s.pixels, badge, x, y)
					}
				}
			}
		}
	}
}

// TestTRAY04_WarningAndProblemDifferByShape compares the badges' masks — the
// pixels each changes against the plain mark — not their colors: the two
// levels must be told apart by shape alone, for color-blind users and at
// 16 px (TRAY-04, ADR 0053 §4). Identical masks would mean the badges differ
// only by color, so each mask must have pixels the other lacks.
func TestTRAY04_WarningAndProblemDifferByShape(t *testing.T) {
	plain := mustTrayPixmaps(t, trayBadgeNone)
	warning := mustTrayPixmaps(t, trayBadgeWarning)
	problem := mustTrayPixmaps(t, trayBadgeProblem)
	for k, s := range trayIconSizes {
		warningMask := trayChangedPixels(plain[k], warning[k])
		problemMask := trayChangedPixels(plain[k], problem[k])
		if len(warningMask) == 0 || len(problemMask) == 0 {
			t.Fatalf("%d px: a badge changed no pixel; nothing was drawn (TRAY-04)", s.pixels)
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
			t.Errorf("%d px: the badges' masks are the same; they differ only by color, not by shape (TRAY-04)", s.pixels)
		}
	}
}

// trayChangedPixels returns the pixels whose bytes differ between the two
// pixmaps — a shape mask that ignores color.
func trayChangedPixels(a, b trayPixmap) map[int]bool {
	mask := make(map[int]bool)
	for i := range a.Data {
		if a.Data[i] != b.Data[i] {
			mask[i/4] = true
		}
	}
	return mask
}

// TestTRAY04_AnUnknownBadgeIsAnError keeps an unknown level from silently
// serving the plain mark, which would hide a problem (TRAY-04).
func TestTRAY04_AnUnknownBadgeIsAnError(t *testing.T) {
	for _, badge := range []trayBadge{-1, 3, 42} {
		pixmaps, err := trayPixmaps(badge)
		if err == nil {
			t.Errorf("badge %d: want an error for an unknown badge", badge)
		}
		if pixmaps != nil {
			t.Errorf("badge %d: want no pixmaps with the error", badge)
		}
	}
}

// mustTrayPixmaps is the tests' trayPixmaps.
func mustTrayPixmaps(t *testing.T, badge trayBadge) []trayPixmap {
	t.Helper()
	pixmaps, err := trayPixmaps(badge)
	if err != nil {
		t.Fatalf("badge %d: %v", badge, err)
	}
	return pixmaps
}
