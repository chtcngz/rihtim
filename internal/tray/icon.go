package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

// The tray's icon (cmd/rihtim-desktop/winres/icon-tray.png, made by icons/make.py) is the app's anchor,
// blue on a dark square. The tray paints the anchor in the level's color, so its blue is never seen.
var anchorColor = color.NRGBA{106, 166, 255, 255}

// The colors of the dark theme (style.css). Idle is its --muted: neither the accent nor a state.
var levelColors = map[Level]color.NRGBA{
	Idle:    {154, 167, 183, 255},
	Running: {61, 220, 132, 255},  // --green
	Warn:    {245, 185, 61, 255},  // --amber
	Bad:     {255, 107, 107, 255}, // --red
}

// Recolor is the icon with its anchor in the level's color.
func Recolor(src image.Image, l Level) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	to, ok := levelColors[l]
	if !ok {
		return out
	}
	// How much of the anchor a pixel holds: the anchor is far bluer than it is red; the rest of the icon
	// (its dark square) is grey. Its edge, half anchor and half square, moves halfway.
	span := float64(anchorColor.B) - float64(anchorColor.R) - 16
	shift := [3]float64{float64(to.R) - float64(anchorColor.R), float64(to.G) - float64(anchorColor.G), float64(to.B) - float64(anchorColor.B)}
	for i := 0; i+3 < len(out.Pix); i += 4 {
		t := (float64(out.Pix[i+2]) - float64(out.Pix[i]) - 16) / span
		if t <= 0 {
			continue
		}
		t = math.Min(t, 1)
		for c := 0; c < 3; c++ {
			out.Pix[i+c] = clamp8(float64(out.Pix[i+c]) + t*shift[c])
		}
	}
	return out
}

func clamp8(v float64) uint8 {
	return uint8(math.Max(0, math.Min(255, math.Round(v))))
}

// Scale is the image at size×size, each pixel the average of the source under it (by area, the
// colors weighted by their opacity), so the icon stays smooth at 16 pixels.
func Scale(src *image.NRGBA, size int) *image.NRGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	fx, fy := float64(sw)/float64(size), float64(sh)/float64(size)
	for y := 0; y < size; y++ {
		y0, y1 := float64(y)*fy, float64(y+1)*fy
		for x := 0; x < size; x++ {
			x0, x1 := float64(x)*fx, float64(x+1)*fx
			var r, g, b, a, w float64
			for sy := int(y0); float64(sy) < y1 && sy < sh; sy++ {
				wy := math.Min(float64(sy+1), y1) - math.Max(float64(sy), y0)
				for sx := int(x0); float64(sx) < x1 && sx < sw; sx++ {
					wx := math.Min(float64(sx+1), x1) - math.Max(float64(sx), x0)
					p := src.Pix[src.PixOffset(src.Bounds().Min.X+sx, src.Bounds().Min.Y+sy):]
					pa := float64(p[3]) * wx * wy
					r += float64(p[0]) * pa
					g += float64(p[1]) * pa
					b += float64(p[2]) * pa
					a += pa
					w += wx * wy
				}
			}
			if a == 0 || w == 0 {
				continue
			}
			o := out.Pix[out.PixOffset(x, y):]
			o[0], o[1], o[2], o[3] = clamp8(r/a), clamp8(g/a), clamp8(b/a), clamp8(a/w)
		}
	}
	return out
}

// PNG is the icon for the level at size×size, PNG-encoded: what the tray takes on Linux.
func PNG(src image.Image, l Level, size int) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, Scale(Recolor(src, l), size)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ICO is the icon for the level as a Windows .ico holding each size given (at most 255), as 32-bit
// bitmaps with their transparency: Windows picks the size its scaling asks for.
func ICO(src image.Image, l Level, sizes ...int) []byte {
	big := Recolor(src, l)
	var images [][]byte
	for _, size := range sizes {
		images = append(images, dib(Scale(big, size)))
	}
	var out bytes.Buffer
	le := binary.LittleEndian
	head := make([]byte, 6)
	le.PutUint16(head[2:], 1) // an icon
	le.PutUint16(head[4:], uint16(len(sizes)))
	out.Write(head)
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		e := make([]byte, 16)
		e[0], e[1] = byte(size), byte(size)
		le.PutUint16(e[4:], 1)  // planes
		le.PutUint16(e[6:], 32) // bits per pixel
		le.PutUint32(e[8:], uint32(len(images[i])))
		le.PutUint32(e[12:], uint32(offset))
		out.Write(e)
		offset += len(images[i])
	}
	for _, img := range images {
		out.Write(img)
	}
	return out.Bytes()
}

// dib is one image of an .ico: a BITMAPINFOHEADER (its height twice the image's, for the mask), the
// pixels bottom row first as BGRA, then the 1-bit mask with the fully transparent pixels set.
func dib(img *image.NRGBA) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	le := binary.LittleEndian
	head := make([]byte, 40)
	le.PutUint32(head[0:], 40)
	le.PutUint32(head[4:], uint32(w))
	le.PutUint32(head[8:], uint32(2*h))
	le.PutUint16(head[12:], 1)
	le.PutUint16(head[14:], 32)
	maskRow := (w + 31) / 32 * 4
	le.PutUint32(head[20:], uint32(w*h*4+maskRow*h))
	pixels := make([]byte, 0, w*h*4)
	mask := make([]byte, maskRow*h)
	for row := 0; row < h; row++ {
		y := h - 1 - row
		for x := 0; x < w; x++ {
			p := img.Pix[img.PixOffset(x, y):]
			pixels = append(pixels, p[2], p[1], p[0], p[3])
			if p[3] == 0 {
				mask[row*maskRow+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	return append(append(head, pixels...), mask...)
}
