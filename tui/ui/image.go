package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/mattn/go-sixel"
	"github.com/soniakeys/quant/median"
	"golang.org/x/image/draw"
)

// Picture is an image that can be shown in any size.
type Picture struct {
	source image.Image
	small  image.Image // for small sizes, which is faster
	colors color.Palette
	scaled map[scaling]*rendered
	bytes  int // of source and small

	mu       sync.Mutex // for what is below, used by goroutines
	nearest  []int16    // color for the upper 5 bits of red, green and blue, or -1
	paletted map[size]*image.Paletted
}

// maxPixels is enough for a picture that fills the screen, and smallPixels for
// one on a card.
const maxPixels, smallPixels = 1600, 640

// NewPicture takes a moment, so it's best used in the background.
func NewPicture(source image.Image) *Picture {
	p := &Picture{source: shrink(source, maxPixels), nearest: make([]int16, 1<<15), scaled: map[scaling]*rendered{}, paletted: map[size]*image.Paletted{}}
	p.small = shrinkFast(p.source, smallPixels)
	p.bytes = pixelBytes(p.source)
	if p.small != p.source {
		p.bytes += pixelBytes(p.small)
	}
	// One is left for the background.
	p.colors = median.Quantizer(255).Quantize(make(color.Palette, 0, 255), shrinkFast(p.small, 160))
	for i := range p.nearest {
		p.nearest[i] = -1
	}
	return p
}

func pixelBytes(source image.Image) int {
	size := source.Bounds().Size()
	return size.X * size.Y * 4
}

// Bytes is about how much memory it takes, with all sizes it was drawn in.
func (p *Picture) Bytes() int {
	total := p.bytes
	for s, out := range p.scaled {
		total += len(out.sixel)
		if out.pixels != nil {
			total += len(out.pixels.Pix)
		}
		if s.sixel && s.top == 0 { // for paletted
			total += s.width * s.cellW * s.height * s.cellH
		}
	}
	return total
}

// shrink makes the longer side of an image as long as given, if it's longer.
func shrink(source image.Image, longest int) image.Image {
	source = shrinkFast(source, longest)
	from := source.Bounds().Size()
	now := max(from.X, from.Y)
	if now <= longest {
		return source
	}
	small := image.NewRGBA(image.Rect(0, 0, max(from.X*longest/now, 1), max(from.Y*longest/now, 1)))
	draw.BiLinear.Scale(small, small.Bounds(), source, source.Bounds(), draw.Src, nil)
	return small
}

// shrinkFast is like shrink, but may leave up to twice the length.
func shrinkFast(source image.Image, longest int) image.Image {
	size := source.Bounds().Size()
	return average(source, max(size.X, size.Y)/longest)
}

// average makes an image n times smaller. It's much faster than scaling, for
// the types that most images have. Others stay as they are.
func average(source image.Image, n int) image.Image {
	bounds := source.Bounds()
	if n < 2 || bounds.Dx() < n || bounds.Dy() < n {
		return source
	}
	small := image.NewRGBA(image.Rect(0, 0, bounds.Dx()/n, bounds.Dy()/n))
	switch source := source.(type) {
	case *image.YCbCr:
		for y := range small.Rect.Max.Y {
			for x := range small.Rect.Max.X {
				var light, blue, red, colors uint32
				fromX, fromY := bounds.Min.X+x*n, bounds.Min.Y+y*n
				for row := range n {
					at := source.YOffset(fromX, fromY+row)
					for _, l := range source.Y[at : at+n] {
						light += uint32(l)
					}
				}
				// Most images have a color only for every second pixel.
				for row := 0; row < n; row += 2 {
					for column := 0; column < n; column += 2 {
						at := source.COffset(fromX+column, fromY+row)
						blue, red, colors = blue+uint32(source.Cb[at]), red+uint32(source.Cr[at]), colors+1
					}
				}
				r, g, b := color.YCbCrToRGB(uint8(light/uint32(n*n)), uint8(blue/colors), uint8(red/colors))
				small.SetRGBA(x, y, color.RGBA{r, g, b, 255})
			}
		}
	case *image.RGBA:
		averagePixels(small, source.Pix, source.Stride, n, false)
	case *image.NRGBA:
		averagePixels(small, source.Pix, source.Stride, n, true)
	default:
		return source
	}
	return small
}

// averagePixels multiplies colors with their alpha if that hasn't been done.
func averagePixels(small *image.RGBA, pixels []byte, stride, n int, multiply bool) {
	for y := range small.Rect.Max.Y {
		for x := range small.Rect.Max.X {
			var sum [4]uint32
			for row := y * n; row < (y+1)*n; row++ {
				for part := pixels[row*stride+x*n*4 : row*stride+(x+1)*n*4]; len(part) >= 4; part = part[4:] {
					alpha := uint32(255)
					if multiply {
						alpha = uint32(part[3])
					}
					for i := range 3 {
						sum[i] += uint32(part[i]) * alpha
					}
					sum[3] += uint32(part[3])
				}
			}
			count := uint32(n * n)
			at := small.PixOffset(x, y)
			for i := range 3 {
				small.Pix[at+i] = uint8(sum[i] / 255 / count)
			}
			small.Pix[at+3] = uint8(sum[3] / count)
		}
	}
}

func (p *Picture) Size() image.Point { return p.source.Bounds().Size() }

type scaling struct {
	size
	top, rows int // the visible part
	sixel     bool
}

type size struct {
	width, height int  // in cells
	cellW, cellH  int  // in pixels
	cover         bool // cut off what doesn't fit, instead of leaving space
	background    Color
}

// rendered is empty while it's in the works.
type rendered struct {
	result chan rendered
	late   bool        // not worth waiting for anymore
	pixels *image.RGBA // two for each cell, above each other
	sixel  string
}

type placement struct {
	rect  Rect
	sixel string
}

type pending struct {
	*rendered
	picture *Picture
}

type imageDrawer struct {
	wanted    []placement       // sixels in this frame
	shown     []placement       // sixels on the screen
	pending   []pending         // what this frame would like to have
	drawn     map[*Picture]bool // in this frame
	visible   map[*Picture]bool // on the screen
	animating bool              // something needs a new frame soon
	workers   chan struct{}
	// since is when each picture got to where it is, in this frame and the last.
	since, sinceBefore map[spot]time.Time
}

type spot struct {
	picture       *Picture
	rect, visible Rect
}

// settleTime is how long a picture is in place before it no longer moves.
const settleTime = 150 * time.Millisecond

func (d *imageDrawer) settled(p spot) bool {
	since, known := d.sinceBefore[p]
	if !known {
		since = time.Now()
	}
	d.since[p] = since
	return time.Since(since) >= settleTime
}

// patience is how long a frame waits for pictures that are on the screen
// already, but cut off differently now. Drawing it without them first would
// make them blink. Others have less time, so that keys always react quickly.
const patience, newPatience = 80 * time.Millisecond, 16 * time.Millisecond

// wait reports whether there is anything new to draw.
func (d *imageDrawer) wait() (news bool) {
	start := time.Now()
	for _, wanted := range d.pending {
		if wanted.result == nil { // the same picture twice
			continue
		}
		limit := newPatience
		if d.visible[wanted.picture] {
			limit = patience
		}
		select {
		case result := <-wanted.result:
			*wanted.rendered, news = result, true
			continue
		default:
		}
		timeout := time.NewTimer(limit - time.Since(start))
		select {
		case result := <-wanted.result:
			*wanted.rendered, news = result, true
		case <-timeout.C:
			wanted.late = true
		}
		timeout.Stop()
	}
	return news
}

func (d *imageDrawer) need(p *Picture, out *rendered) {
	if !out.late {
		d.pending = append(d.pending, pending{out, p})
	}
}

// scale draws a picture in the given size.
func (p *Picture) scale(s size) *image.RGBA {
	width, height := s.width*s.cellW, s.height*s.cellH
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, out.Bounds(), image.NewUniform(s.background.rgba()), image.Point{}, draw.Src)
	from := p.Size()
	if from.X == 0 || from.Y == 0 {
		return out
	}
	w, h := width, from.Y*width/from.X
	if h > height != s.cover {
		w, h = from.X*height/from.Y, height
	}
	x, y := (width-w)/2, (height-h)/2
	source := p.source
	if max(w, h) <= smallPixels {
		source = p.small
	}
	source = shrinkFast(source, 2*max(w, h, 1))
	draw.BiLinear.Scale(out, image.Rect(x, y, x+max(w, 1), y+max(h, 1)), source, source.Bounds(), draw.Over, nil)
	return out
}

func (c Color) rgba() color.RGBA { return color.RGBA{c.R, c.G, c.B, 255} }

// prepare does the slow part of a sixel once for each size, which is scaling
// it.
func (p *Picture) prepare(s size) *image.Paletted {
	p.mu.Lock()
	defer p.mu.Unlock()
	if out := p.paletted[s]; out != nil {
		return out
	}
	scaled, background := p.scale(s), s.background.rgba()
	out := image.NewPaletted(scaled.Bounds(), append(slices.Clip(p.colors), background))
	for i := range out.Pix {
		c := color.RGBA{scaled.Pix[i*4], scaled.Pix[i*4+1], scaled.Pix[i*4+2], 255}
		if c == background || len(p.colors) == 0 {
			out.Pix[i] = uint8(len(p.colors))
			continue
		}
		at := int(c.R)>>3<<10 | int(c.G)>>3<<5 | int(c.B)>>3
		if p.nearest[at] < 0 {
			p.nearest[at] = int16(p.colors.Index(color.RGBA{c.R&^7 | 4, c.G&^7 | 4, c.B&^7 | 4, 255}))
		}
		out.Pix[i] = uint8(p.nearest[at])
	}
	if len(p.paletted) >= 4 { // from resizing
		clear(p.paletted)
	}
	p.paletted[s] = out
	return out
}

// CellRatio is how much higher than wide a cell is.
func (u *UI) CellRatio() float64 {
	if u.SixelCell.W > 0 {
		return float64(u.SixelCell.H) / float64(u.SixelCell.W)
	}
	return 2
}

// Backdrop covers an area with a picture that text can be written on.
func (u *UI) Backdrop(r Rect, p *Picture) {
	sixels := u.SixelCell
	u.SixelCell.W = 0
	u.Image(r, p, true, u.Theme.Base100)
	u.SixelCell = sixels
}

// Image shows a picture, or an empty area until it's ready.
func (u *UI) Image(r Rect, p *Picture, cover bool, background Color) {
	visible := r.Intersect(u.clip)
	if p == nil || r.Empty() {
		u.Fill(r, background)
		return
	}
	s := scaling{size{r.W, r.H, u.SixelCell.W, u.SixelCell.H, cover, background}, visible.Y - r.Y, visible.H, true}
	if visible.Empty() {
		// It's close enough to be drawn, so it may be scrolled to next.
		if s.top, s.rows = 0, r.H; u.SixelCell.W > 0 {
			u.render(p, s)
		}
		return
	}
	// Drawing on the last row can make the terminal scroll.
	possible := visible.W == r.W && u.SixelCell.W > 0 && visible.Y+visible.H < u.height
	if possible && u.MovingBlocks && !u.images.settled(spot{p, r, visible}) {
		u.Animate()
	} else if possible && !u.covered(visible) {
		out := u.render(p, s)
		if out.sixel == "" {
			u.Fill(r, background)
			u.images.need(p, out)
			return
		}
		// The text below has a color that nothing else has. So it only
		// gets written, and with that erases the image, when it's gone.
		style := tcell.StyleDefault.Foreground(tcell.NewRGBColor(1, 2, 3)).Background(background.tcell())
		u.screen.FillArea(visible.X, visible.Y, visible.W, visible.H, ' ', style)
		u.images.wanted = append(u.images.wanted, placement{visible, out.sixel})
		u.images.drawn[p] = true
		return
	}
	s.cellW, s.cellH, s.top, s.rows, s.sixel = 1, 2, 0, r.H, false
	out := u.render(p, s)
	if out.pixels == nil {
		u.Fill(r, background)
		u.images.need(p, out)
		return
	}
	u.images.drawn[p] = true
	at := func(x, y int) tcell.Color {
		c := out.pixels.RGBAAt(x, y)
		return Color{c.R, c.G, c.B}.tcell()
	}
	for y := visible.Y; y < visible.Y+visible.H; y++ {
		for x := visible.X; x < visible.X+visible.W; x++ {
			upper, lower := at(x-r.X, (y-r.Y)*2), at(x-r.X, (y-r.Y)*2+1)
			u.screen.Put(x, y, "▀", tcell.StyleDefault.Foreground(upper).Background(lower))
		}
	}
}

func (u *UI) render(p *Picture, s scaling) *rendered {
	if out := p.scaled[s]; out != nil {
		select {
		case result := <-out.result:
			*out = result
		default:
		}
		return out
	}
	if len(p.scaled) > 40 { // from scrolling and resizing
		clear(p.scaled)
	}
	result := make(chan rendered, 1)
	out := &rendered{result: result}
	p.scaled[s] = out
	if u.images.workers == nil {
		u.images.workers = make(chan struct{}, runtime.NumCPU())
	}
	go func() {
		u.images.workers <- struct{}{}
		defer func() { <-u.images.workers }()
		var done rendered
		if s.sixel {
			part := p.prepare(s.size).SubImage(image.Rect(0, s.top*s.cellH, s.width*s.cellW, (s.top+s.rows)*s.cellH))
			var data bytes.Buffer
			if sixel.NewEncoder(&data).Encode(part) == nil {
				done.sixel = data.String()
			}
		} else {
			done.pixels = p.scale(s.size)
		}
		result <- done
		u.Do(func() {}) // draws it, if no frame has waited
	}()
	return out
}

// show returns what draws the sixels that aren't on the screen yet.
func (d *imageDrawer) show() string {
	if slices.Equal(d.wanted, d.shown) {
		return ""
	}
	var out strings.Builder
	for _, p := range d.wanted {
		if !slices.Contains(d.shown, p) {
			fmt.Fprintf(&out, "\x1b7\x1b[%d;%dH%s\x1b8", p.rect.Y+1, p.rect.X+1, p.sixel)
		}
	}
	d.shown = d.wanted
	return out.String()
}

// Animate asks for another frame soon, even if nothing happens until then.
func (u *UI) Animate() { u.images.animating = true }

// Spinner shows that something takes time.
func (u *UI) Spinner(x, y int) {
	u.Animate()
	u.Print(x, y, spinner[u.frames()%len(spinner)], Style{Color: u.Theme.Primary, Bold: true})
}
