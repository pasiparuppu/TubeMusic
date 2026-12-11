// Command icon draws TubeMusic's icons from one mark, an eighth note,
// centered in its tile:
//
//   - resources/icon.png, the icon of macOS, Windows and Linux builds, on
//     the 1024-pixel grid of macOS icons: an 824-pixel tile over a soft
//     shadow, violet with a white mark;
//   - resources/icon-dev.png, the same in lavender with a violet mark, the
//     icon of mygo dev builds;
//   - icon/AppIcon.icon and icon/AppIcon-dev.icon, the Icon Composer
//     documents that macOS 26 and later render in Liquid Glass: the mark as
//     their one layer, over the fill each icon.json gives;
//   - internal/app/shell/appicon.png, the tile alone, 64 across, for the
//     pane's header, and internal/app/tray/tray.png, the same, for the
//     notification area of Windows and Linux;
//   - internal/app/tray/tray-template.png, the mark alone, black on
//     transparent for macOS to tint in the menu bar, at 2× of its 18 points.
//
// Run it from the repository root, on any system:
//
//	go run ./icon
//
// With -preview dir, it also writes each icon enlarged over light and dark
// grounds there, to check by eye.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type pt struct{ x, y float64 }

// The mark, as first drawn on a 1024 square, which fit centers and scales:
// the note's stem and its flag, lines drawn bar wide with round caps, the
// flag a curve from the stem's top out and down, and its head at the
// stem's foot, an oval tilted back that hides the stem's end.
const bar = 80

var (
	stem = [2]pt{{560, 250}, {560, 690}}
	tail = cubic(pt{560, 250}, pt{590, 360}, pt{740, 370}, pt{720, 540}, 24)
	head = struct {
		c      pt
		rx, ry float64
		tilt   float64 // degrees, clockwise
	}{pt{486, 706}, 124, 92, -22}
	// lines are the mark's straight runs: its stem, and its flag, tail, in short
	// pieces.
	lines = append([][2]pt{stem}, tail...)
)

// cubic is the Bézier curve from a to d, pulled toward b and c, as n
// straight pieces.
func cubic(a, b, c, d pt, n int) [][2]pt {
	at := func(t float64) pt {
		u := 1 - t
		w := [4]float64{u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t}
		return pt{w[0]*a.x + w[1]*b.x + w[2]*c.x + w[3]*d.x, w[0]*a.y + w[1]*b.y + w[2]*c.y + w[3]*d.y}
	}
	var out [][2]pt
	for i := range n {
		out = append(out, [2]pt{at(float64(i) / float64(n)), at(float64(i+1) / float64(n))})
	}
	return out
}

func segDist(q, a, b pt) float64 {
	bx, by := b.x-a.x, b.y-a.y
	h := math.Max(0, math.Min(1, ((q.x-a.x)*bx+(q.y-a.y)*by)/(bx*bx+by*by)))
	return math.Hypot(q.x-a.x-bx*h, q.y-a.y-by*h)
}

// shape is the signed distance from q to the mark, on its own square.
func shape(q pt) float64 {
	d := math.Inf(1)
	for _, l := range lines {
		d = math.Min(d, segDist(q, l[0], l[1]))
	}
	d -= bar / 2
	// The oval's, nearly: its distance where it is round, which is close
	// enough to smooth its edge.
	t := -head.tilt * math.Pi / 180
	x, y := q.x-head.c.x, q.y-head.c.y
	x, y = x*math.Cos(t)-y*math.Sin(t), x*math.Sin(t)+y*math.Cos(t)
	e := (math.Hypot(x/head.rx, y/head.ry) - 1) * math.Min(head.rx, head.ry)
	return math.Min(d, e)
}

// placed is the mark scaled by k about the origin and moved by off.
type placed struct {
	k   float64
	off pt
}

func (p placed) pt(q pt) pt { return pt{q.x*p.k + p.off.x, q.y*p.k + p.off.y} }

// fit places the mark's bounds centered in a square side across, its wider
// side span of it.
func fit(side, span float64) placed {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for y := 0.0; y < 1024; y++ {
		for x := 0.0; x < 1024; x++ {
			if shape(pt{x, y}) < 0 {
				x0, y0, x1, y1 = math.Min(x0, x), math.Min(y0, y), math.Max(x1, x+1), math.Max(y1, y+1)
			}
		}
	}
	k := span / math.Max(x1-x0, y1-y0)
	return placed{k, pt{side/2 - (x0+x1)/2*k, side/2 - (y0+y1)/2*k}}
}

// markDist is the signed distance from q to the mark placed by p.
func markDist(q pt, p placed) float64 {
	return shape(pt{(q.x - p.off.x) / p.k, (q.y - p.off.y) / p.k}) * p.k
}

// tileDist is the signed distance from q to a rounded square at o, side
// across, its corners radius r.
func tileDist(q, o pt, side, r float64) float64 {
	c := side / 2
	dx := math.Abs(q.x-o.x-c) - (c - r)
	dy := math.Abs(q.y-o.y-c) - (c - r)
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - r
}

// cover is how much of a pixel a shape covers, from the signed distance at
// its center.
func cover(d float64) float64 { return math.Max(0, math.Min(1, 0.5-d)) }

// look is an icon's colors: its tile's, top to foot, and its mark's.
type look struct{ top, foot, ink color.NRGBA }

var (
	app = look{rgb(0x8B6CFF), rgb(0x4B2FD6), rgb(0xFFFFFF)}
	dev = look{rgb(0xF3EFFF), rgb(0xDCD3FF), rgb(0x5B3FE0)}
)

func rgb(v uint32) color.NRGBA { return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255} }

func mix(a, b color.NRGBA, t float64) color.NRGBA {
	l := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-t) + float64(y)*t)) }
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 255}
}

// markSpan is how much of a tile's side the mark's wider side spans.
const markSpan = 0.64

// tile draws the icon's tile, side across at o on a canvas px across, the
// mark centered in it.
func tile(px int, o pt, side float64, lk look) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	p := fit(side, side*markSpan)
	p.off = pt{p.off.x + o.x, p.off.y + o.y}
	r := side * 0.2237 // the corners of macOS's icon grid, 185 of 824
	for y := 0; y < px; y++ {
		for x := 0; x < px; x++ {
			q := pt{float64(x) + 0.5, float64(y) + 0.5}
			a := cover(tileDist(q, o, side, r))
			if a == 0 {
				continue
			}
			c := mix(lk.top, lk.foot, math.Max(0, math.Min(1, (q.y-o.y)/side)))
			c = mix(c, lk.ink, cover(markDist(q, p)))
			c.A = uint8(math.Round(a * 255))
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// gridIcon is the icon on the 1024-pixel grid of macOS icons: an
// 824-pixel tile, centered, over a soft shadow.
func gridIcon(lk look) *image.NRGBA {
	const canvas, body = 1024, 824
	at := pt{(canvas - body) / 2, (canvas - body) / 2}
	src := tile(canvas, at, body, lk)
	dst := image.NewNRGBA(src.Bounds())
	shadow := image.NewAlpha(src.Bounds())
	draw.Draw(shadow, src.Bounds().Add(image.Pt(0, 12)), src, image.Point{}, draw.Src)
	blur(shadow, 10)
	draw.DrawMask(dst, dst.Bounds(), image.NewUniform(color.NRGBA{A: 72}), image.Point{}, shadow, image.Point{}, draw.Over)
	draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Over)
	return dst
}

// template is the mark alone, black, px across, its wider side span of it.
func template(px int, span float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	p := fit(float64(px), span)
	for y := 0; y < px; y++ {
		for x := 0; x < px; x++ {
			// 8×8 samples: a stroke a few pixels wide needs more than the
			// distance at the center to come out even.
			hit := 0.0
			for j := 0; j < 8; j++ {
				for i := 0; i < 8; i++ {
					q := pt{float64(x) + (float64(i)+0.5)/8, float64(y) + (float64(j)+0.5)/8}
					if markDist(q, p) < 0 {
						hit++
					}
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{A: uint8(math.Round(hit * 255 / 64))})
		}
	}
	return img
}

// markSVG is the mark as an Icon Composer layer on its 1024-point canvas,
// in ink.
func markSVG(ink color.NRGBA) string {
	p := fit(1024, 1024*markSpan)
	col := fmt.Sprintf("#%02X%02X%02X", ink.R, ink.G, ink.B)
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024">` + "\n")
	for _, run := range [][][2]pt{{stem}, tail} {
		a := p.pt(run[0][0])
		fmt.Fprintf(&b, `<path d="M%s %s`, n(a.x), n(a.y))
		for _, l := range run {
			z := p.pt(l[1])
			fmt.Fprintf(&b, `L%s %s`, n(z.x), n(z.y))
		}
		fmt.Fprintf(&b, `" fill="none" stroke="%s" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round"/>`+"\n", col, n(bar*p.k))
	}
	c := p.pt(head.c)
	fmt.Fprintf(&b, `<ellipse cx="%s" cy="%s" rx="%s" ry="%s" transform="rotate(%s %s %s)" fill="%s"/>`+"\n",
		n(c.x), n(c.y), n(head.rx*p.k), n(head.ry*p.k), n(head.tilt), n(c.x), n(c.y), col)
	b.WriteString("</svg>\n")
	return b.String()
}

func n(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// blur approximates a Gaussian blur of the given radius with three box
// blurs in each direction.
func blur(m *image.Alpha, radius int) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	buf := make([]uint8, len(m.Pix))
	pass := func(src, dst []uint8, count, length, stride, step int) {
		for line := range count {
			base := line * stride
			sum := 0
			for i := -radius; i <= radius; i++ {
				sum += int(src[base+min(max(i, 0), length-1)*step])
			}
			for i := range length {
				dst[base+i*step] = uint8(sum / (2*radius + 1))
				sum += int(src[base+min(i+radius+1, length-1)*step]) - int(src[base+max(i-radius, 0)*step])
			}
		}
	}
	for range 3 {
		pass(m.Pix, buf, h, w, m.Stride, 1)
		pass(buf, m.Pix, w, h, 1, m.Stride)
	}
}

// preview puts img on a light ground and a dark one, enlarged zoom times
// with nearest pixels.
func preview(img *image.NRGBA, zoom int) *image.NRGBA {
	w := img.Bounds().Dx()
	pad := w / 4
	side := w + 2*pad
	grounds := []color.NRGBA{{243, 243, 243, 255}, {32, 32, 32, 255}}
	out := image.NewNRGBA(image.Rect(0, 0, side*2*zoom, side*zoom))
	for g, ground := range grounds {
		cell := image.NewNRGBA(image.Rect(0, 0, side, side))
		draw.Draw(cell, cell.Bounds(), image.NewUniform(ground), image.Point{}, draw.Src)
		draw.Draw(cell, img.Bounds().Add(image.Pt(pad, pad)), img, image.Point{}, draw.Over)
		for y := 0; y < side*zoom; y++ {
			for x := 0; x < side*zoom; x++ {
				out.SetNRGBA(g*side*zoom+x, y, cell.NRGBAAt(x/zoom, y/zoom))
			}
		}
	}
	return out
}

func save(name string, img image.Image) {
	f, err := os.Create(name)
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}

func write(name, s string) {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(s), 0o644); err != nil {
		log.Fatal(err)
	}
}

func main() {
	dir := flag.String("preview", "", "a directory for previews")
	flag.Parse()

	small := tile(64, pt{}, 64, app)
	icons := map[string]*image.NRGBA{
		"resources/icon.png":                  gridIcon(app),
		"resources/icon-dev.png":              gridIcon(dev),
		"internal/app/shell/appicon.png":      small,
		"internal/app/tray/tray.png":          small,
		"internal/app/tray/tray-template.png": template(36, 36*15.6/18),
	}
	for name, img := range icons {
		save(name, img)
	}
	for doc, lk := range map[string]look{"icon/AppIcon.icon": app, "icon/AppIcon-dev.icon": dev} {
		write(filepath.Join(doc, "Assets", "mark.svg"), markSVG(lk.ink))
	}

	if *dir != "" {
		if err := os.MkdirAll(*dir, 0o755); err != nil {
			log.Fatal(err)
		}
		save(filepath.Join(*dir, "icon.png"), preview(icons["resources/icon.png"], 1))
		save(filepath.Join(*dir, "icon-dev.png"), preview(icons["resources/icon-dev.png"], 1))
		save(filepath.Join(*dir, "small.png"), preview(small, 6))
		save(filepath.Join(*dir, "small-16.png"), preview(tile(16, pt{}, 16, app), 16))
		save(filepath.Join(*dir, "tray-template.png"), preview(icons["internal/app/tray/tray-template.png"], 8))
	}
}
