package main

import (
	"image"
	"math"
	"slices"
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	// spriteDesignSpan covers [-48, +48] around the 64-unit character frame so separator
	// strokes and the floating widget's soft halo shadow never clip.
	spriteDesignSpan = 96
	spriteHalfDesign = spriteDesignSpan / 2
	spritePPU        = 3 // pixels per design unit (288x288, mipmapped automatically by mygo)
	spritePx         = spriteDesignSpan * spritePPU

	bodySpriteCacheLimit = 256

	// circleSpritePx holds a 96x96 unit circle (radius 46 with 2px transparent margin so
	// GPU linear filtering never clips edge pixels). Stretching it via OpImage produces an
	// exact mathematical ellipse on the GPU without CPU path rasterization.
	circleSpritePx     = 96
	circleSpriteRadius = 46.0
	circleSpritePad    = float32(circleSpritePx) / (2 * circleSpriteRadius)
)

var (
	circleSpritesOnce sync.Once
	eyeWhiteCircle    *ui.Bitmap
	eyeInkCircle      *ui.Bitmap
)

func eyeCircleSprite(white bool) *ui.Bitmap {
	circleSpritesOnce.Do(func() {
		eyeWhiteCircle = bakeCircleSprite(eyeWhite)
		eyeInkCircle = bakeCircleSprite(eyeInk)
	})
	if white {
		return eyeWhiteCircle
	}
	return eyeInkCircle
}

func bakeCircleSprite(c ui.Color) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, circleSpritePx, circleSpritePx))
	pix := img.Pix
	cr, cg, cb := float32(c.R)/255, float32(c.G)/255, float32(c.B)/255
	center := float64(circleSpritePx) / 2
	for y := range circleSpritePx {
		dy := float64(y) + 0.5 - center
		for x := range circleSpritePx {
			dx := float64(x) + 0.5 - center
			dist := math.Hypot(dx, dy)
			cov := float32(circleSpriteRadius + 0.5 - dist)
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			off := (y*circleSpritePx + x) * 4
			pix[off+0] = clampByte(cr * cov)
			pix[off+1] = clampByte(cg * cov)
			pix[off+2] = clampByte(cb * cov)
			pix[off+3] = clampByte(cov)
		}
	}
	return ui.NewBitmap(img)
}

type shapeField struct {
	mask []float32 // 4x4 supersampled interior coverage in [0, 1]
	dist []float32 // Euclidean distance outside the body contour, in design units
}

var (
	shapeFieldOnce [len(bodies)]sync.Once
	shapeFields    [len(bodies)]shapeField
)

func bodyShapeField(shape int) *shapeField {
	shapeFieldOnce[shape].Do(func() {
		shapeFields[shape] = buildShapeField(bodyOutline(bodies[shape]))
	})
	return &shapeFields[shape]
}

func buildShapeField(outline []point) shapeField {
	const n = spritePx * spritePx
	mask := rasterizePolygonMask(outline, spritePx, spritePPU, spriteHalfDesign)

	const inf = float32(1e18)
	d2 := make([]float32, n)
	for i, cov := range mask {
		if cov >= 0.5 {
			d2[i] = 0
		} else {
			d2[i] = inf
		}
	}
	edt2D(d2, spritePx, spritePx)

	dist := make([]float32, n)
	invPPU := float32(1.0 / spritePPU)
	halfPx := 0.5 * invPPU
	for i, v := range d2 {
		if v <= 0 {
			dist[i] = 0
		} else {
			d := float32(math.Sqrt(float64(v)))*invPPU - halfPx
			if d < 0 {
				d = 0
			}
			dist[i] = d
		}
	}
	return shapeField{mask: mask, dist: dist}
}

// rasterizePolygonMask renders a closed polygon in centered design units into a w x w
// coverage buffer using 4x4 supersampling.
func rasterizePolygonMask(outline []point, w int, ppu, halfDesign float32) []float32 {
	mask := make([]float32, w*w)
	if len(outline) < 3 {
		return mask
	}
	type edge struct {
		x0, y0, x1, y1 float32
		invSlope       float32
	}
	edges := make([]edge, 0, len(outline))
	for i := range outline {
		a := outline[i]
		b := outline[(i+1)%len(outline)]
		ax, ay := (a.x+halfDesign)*ppu, (a.y+halfDesign)*ppu
		bx, by := (b.x+halfDesign)*ppu, (b.y+halfDesign)*ppu
		if ay == by {
			continue
		}
		if ay > by {
			ax, ay, bx, by = bx, by, ax, ay
		}
		edges = append(edges, edge{
			x0: ax, y0: ay, x1: bx, y1: by,
			invSlope: (bx - ax) / (by - ay),
		})
	}

	const sub = 4
	const subInv = 1.0 / float32(sub)
	const weight = 1.0 / float32(sub*sub)
	var xs []float32

	for y := range w {
		row := mask[y*w : (y+1)*w]
		for sy := range sub {
			fy := float32(y) + (float32(sy)+0.5)*subInv
			xs = xs[:0]
			for _, e := range edges {
				if fy >= e.y0 && fy < e.y1 {
					xs = append(xs, e.x0+(fy-e.y0)*e.invSlope)
				}
			}
			if len(xs) < 2 {
				continue
			}
			slices.Sort(xs)
			for i := 0; i+1 < len(xs); i += 2 {
				xStart := xs[i]
				xEnd := xs[i+1]
				if xEnd <= 0 || xStart >= float32(w) {
					continue
				}
				px0 := max(0, int(math.Floor(float64(xStart))))
				px1 := min(w-1, int(math.Floor(float64(xEnd))))
				for px := px0; px <= px1; px++ {
					fx := float32(px)
					if xStart <= fx && xEnd >= fx+1 {
						row[px] += subInv
						continue
					}
					hits := 0
					for sx := range sub {
						sampleX := fx + (float32(sx)+0.5)*subInv
						if sampleX >= xStart && sampleX < xEnd {
							hits++
						}
					}
					if hits > 0 {
						row[px] += float32(hits) * weight
					}
				}
			}
		}
	}
	return mask
}

// edt2D computes the exact squared Euclidean distance transform in-place (Felzenszwalb &
// Huttenlocher, O(w*h)).
func edt2D(d []float32, w, h int) {
	n := max(w, h)
	f := make([]float32, n)
	g := make([]float32, n)
	v := make([]int, n)
	z := make([]float32, n+1)

	for x := range w {
		for y := range h {
			f[y] = d[y*w+x]
		}
		edt1D(f[:h], g[:h], v, z)
		for y := range h {
			d[y*w+x] = g[y]
		}
	}
	for y := range h {
		row := d[y*w : (y+1)*w]
		copy(f[:w], row)
		edt1D(f[:w], row, v, z)
	}
}

func edt1D(f, out []float32, v []int, z []float32) {
	n := len(f)
	if n == 0 {
		return
	}
	const inf = float32(1e18)
	k := 0
	v[0] = 0
	z[0] = -inf
	z[1] = inf
	for q := 1; q < n; q++ {
		if f[q] >= inf*0.5 {
			continue
		}
		var s float32
		for {
			r := v[k]
			if f[r] >= inf*0.5 {
				s = -inf
			} else {
				fq := f[q] + float32(q*q)
				fr := f[r] + float32(r*r)
				s = (fq - fr) / float32(2*(q-r))
			}
			if s > z[k] {
				break
			}
			k--
			if k < 0 {
				k = 0
				s = -inf
				break
			}
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = inf
	}
	k = 0
	for q := range n {
		for z[k+1] < float32(q) {
			k++
		}
		r := v[k]
		if f[r] >= inf*0.5 {
			out[q] = inf
		} else {
			dq := float32(q - r)
			out[q] = dq*dq + f[r]
		}
	}
}

type bodySpriteKey struct {
	shape    int
	hue      int
	sep      ui.Color
	sepScale uint16
	shadow   ui.Color
}

var (
	bodySpriteMu    sync.Mutex
	bodySpriteCache = map[bodySpriteKey]*ui.Bitmap{}
)

func getBodySprite(ch character, sep ui.Color, sepScale float32, shadow ui.Color) *ui.Bitmap {
	if sep.A == 0 {
		sep = ui.Color{}
		sepScale = 0
	}
	if shadow.A == 0 {
		shadow = ui.Color{}
	}
	key := bodySpriteKey{
		shape:    ch.shape,
		hue:      ch.hue,
		sep:      sep,
		sepScale: uint16(math.Round(float64(sepScale * 1000))),
		shadow:   shadow,
	}

	bodySpriteMu.Lock()
	if bm, ok := bodySpriteCache[key]; ok {
		bodySpriteMu.Unlock()
		return bm
	}
	bodySpriteMu.Unlock()

	bm := bakeBodySprite(ch, sep, sepScale, shadow)

	bodySpriteMu.Lock()
	if len(bodySpriteCache) >= bodySpriteCacheLimit {
		clear(bodySpriteCache)
	}
	if existing, ok := bodySpriteCache[key]; ok {
		bodySpriteMu.Unlock()
		return existing
	}
	bodySpriteCache[key] = bm
	bodySpriteMu.Unlock()
	return bm
}

func bakeBodySprite(ch character, sep ui.Color, sepScale float32, shadow ui.Color) *ui.Bitmap {
	field := bodyShapeField(ch.shape)
	img := image.NewRGBA(image.Rect(0, 0, spritePx, spritePx))
	pix := img.Pix

	bodyCol := ch.color()
	br, bg, bb := float32(bodyCol.R)/255, float32(bodyCol.G)/255, float32(bodyCol.B)/255
	sr, sg, sb, sa := float32(sep.R)/255, float32(sep.G)/255, float32(sep.B)/255, float32(sep.A)/255
	hr, hg, hb, ha := float32(shadow.R)/255, float32(shadow.G)/255, float32(shadow.B)/255, float32(shadow.A)/255

	sepHalf := sepScale * 64 / 2
	hasSep := sep.A > 0 && sepHalf > 0
	hasShadow := shadow.A > 0

	// Shadow shifts +0.6 design units downward (matching the original halo offset) and
	// decays smoothly outward from the separator edge with a soft Gaussian profile.
	shadowShiftPx := int(math.Round(0.6 * spritePPU))
	const shadowSigma = float32(3.4)
	const shadowInvTwoVar = 1.0 / (2 * shadowSigma * shadowSigma)
	const shadowCutoff = float32(10.5)
	const shadowStrength = float32(0.62)

	for y := range spritePx {
		rowOff := y * spritePx
		shY := y - shadowShiftPx
		for x := range spritePx {
			idx := rowOff + x
			var r, g, b, a float32

			if hasShadow && shY >= 0 && shY < spritePx {
				d := field.dist[shY*spritePx+x]
				dOut := d - sepHalf
				if dOut < 0 {
					dOut = 0
				}
				if dOut < shadowCutoff {
					fall := float32(math.Exp(float64(-dOut * dOut * shadowInvTwoVar)))
					if dOut > shadowCutoff-2.0 {
						fall *= (shadowCutoff - dOut) / 2.0
					}
					al := ha * shadowStrength * fall
					r, g, b, a = hr*al, hg*al, hb*al, al
				}
			}

			if hasSep {
				d := field.dist[idx]
				cov := (sepHalf + 0.5/spritePPU - d) * spritePPU
				if cov > 0 {
					if cov > 1 {
						cov = 1
					}
					al := sa * cov
					inv := 1 - al
					r = sr*al + r*inv
					g = sg*al + g*inv
					b = sb*al + b*inv
					a = al + a*inv
				}
			}

			if cov := field.mask[idx]; cov > 0 {
				inv := 1 - cov
				r = br*cov + r*inv
				g = bg*cov + g*inv
				b = bb*cov + b*inv
				a = cov + a*inv
			}

			if a > 0 {
				off := idx * 4
				pix[off+0] = clampByte(r)
				pix[off+1] = clampByte(g)
				pix[off+2] = clampByte(b)
				pix[off+3] = clampByte(a)
			}
		}
	}
	return ui.NewBitmap(img)
}

func clampByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}
