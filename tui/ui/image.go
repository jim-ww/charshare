package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/mattn/go-sixel"
	"golang.org/x/image/draw"
)

// Picture is an image that can be shown in any size.
type Picture struct {
	source image.Image
	scaled map[scaling]*rendered
}

// maxPixels is enough for a picture that fills the screen.
const maxPixels = 1600

func NewPicture(source image.Image) *Picture {
	size := source.Bounds().Size()
	if longest := max(size.X, size.Y); longest > maxPixels {
		small := image.NewRGBA(image.Rect(0, 0, max(size.X*maxPixels/longest, 1), max(size.Y*maxPixels/longest, 1)))
		draw.ApproxBiLinear.Scale(small, small.Bounds(), source, source.Bounds(), draw.Src, nil)
		source = small
	}
	return &Picture{source: source, scaled: map[scaling]*rendered{}}
}

func (p *Picture) Size() image.Point { return p.source.Bounds().Size() }

type scaling struct {
	width, height int  // in cells
	top, rows     int  // the visible part
	cover         bool // cut off what doesn't fit, instead of leaving space
	background    Color
	sixel         bool
}

// rendered is nil inside while it's in the works.
type rendered struct {
	pixels *image.RGBA // two for each cell, above each other
	sixel  string
}

type placement struct {
	rect  Rect
	sixel string
}

type imageDrawer struct {
	wanted    []placement // sixels in this frame
	shown     []placement // sixels on the screen
	animating bool        // something needs a new frame soon
	// since is when each picture got to where it is, in this frame and the last.
	since, sinceBefore map[spot]time.Time
	workers            chan struct{}
}

type spot struct {
	picture       *Picture
	rect, visible Rect
}

// settleTime is how long a picture stays in place before it's drawn as a
// sixel. While it moves, characters are much faster.
const settleTime = 150 * time.Millisecond

// settled reports whether a picture isn't moving.
func (d *imageDrawer) settled(p spot) bool {
	since, known := d.sinceBefore[p]
	if !known {
		since = time.Now()
	}
	d.since[p] = since
	return time.Since(since) >= settleTime
}

// scale draws the visible part of a picture into pixels of the given size.
func (p *Picture) scale(s scaling, cellW, cellH int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, s.top*cellH, s.width*cellW, (s.top+s.rows)*cellH))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.RGBA{s.background.R, s.background.G, s.background.B, 255}), image.Point{}, draw.Src)
	size := p.Size()
	if size.X == 0 || size.Y == 0 {
		return out
	}
	width, height := s.width*cellW, s.height*cellH
	w, h := width, size.Y*width/size.X
	if h > height != s.cover {
		w, h = size.X*height/size.Y, height
	}
	x, y := (width-w)/2, (height-h)/2
	draw.BiLinear.Scale(out, image.Rect(x, y, x+max(w, 1), y+max(h, 1)), p.source, p.source.Bounds(), draw.Over, nil)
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
	if visible.Empty() || p == nil {
		u.Fill(r, background)
		return
	}
	s := scaling{width: r.W, height: r.H, top: visible.Y - r.Y, rows: visible.H, cover: cover, background: background}
	// Drawing on the last row can make the terminal scroll.
	possible := u.SixelCell.W > 0 && visible.W == r.W && visible.Y+visible.H < u.height
	if possible && !u.images.settled(spot{p, r, visible}) {
		u.Animate()
	} else if possible && !u.covered(visible) {
		s.sixel = true
		if out := u.render(p, s); out.sixel != "" {
			// The text below has a color that nothing else has. So it only
			// gets written, and with that erases the image, when it's gone.
			style := tcell.StyleDefault.Foreground(tcell.NewRGBColor(1, 2, 3)).Background(background.tcell())
			u.screen.FillArea(visible.X, visible.Y, visible.W, visible.H, ' ', style)
			u.images.wanted = append(u.images.wanted, placement{visible, out.sixel})
			return
		}
	}
	s.top, s.rows, s.sixel = 0, r.H, false
	out := u.render(p, s)
	if out.pixels == nil {
		u.Fill(r, background)
		return
	}
	at := func(x, y int) Color {
		c := out.pixels.RGBAAt(x, y)
		return Color{c.R, c.G, c.B}
	}
	for y := visible.Y; y < visible.Y+visible.H; y++ {
		for x := visible.X; x < visible.X+visible.W; x++ {
			below := at(x-r.X, (y-r.Y)*2+1)
			u.Print(x, y, "▀", Style{Color: at(x-r.X, (y-r.Y)*2), Background: &below})
		}
	}
}

func (u *UI) render(p *Picture, s scaling) *rendered {
	if out := p.scaled[s]; out != nil {
		return out
	}
	if len(p.scaled) > 40 { // from scrolling and resizing
		clear(p.scaled)
	}
	out := &rendered{}
	p.scaled[s] = out
	if u.images.workers == nil {
		u.images.workers = make(chan struct{}, 3)
	}
	cell := u.SixelCell
	go func() {
		u.images.workers <- struct{}{}
		defer func() { <-u.images.workers }()
		var done rendered
		if s.sixel {
			var data bytes.Buffer
			if sixel.NewEncoder(&data).Encode(p.scale(s, cell.W, cell.H)) == nil {
				done.sixel = data.String()
			}
		} else {
			done.pixels = p.scale(s, 1, 2)
		}
		u.Do(func() { *out = done })
	}()
	return out
}

// show draws the sixels that aren't on the screen yet.
func (d *imageDrawer) show(u *UI) {
	if slices.Equal(d.wanted, d.shown) {
		return
	}
	var out strings.Builder
	for _, p := range d.wanted {
		if !slices.Contains(d.shown, p) {
			fmt.Fprintf(&out, "\x1b7\x1b[%d;%dH%s\x1b8", p.rect.Y+1, p.rect.X+1, p.sixel)
		}
	}
	d.shown = d.wanted
	if tty, ok := u.screen.Tty(); ok && out.Len() > 0 {
		tty.Write([]byte(out.String()))
	}
}

// Animate asks for another frame soon, even if nothing happens until then.
func (u *UI) Animate() { u.images.animating = true }

// Spinner shows that something takes time.
func (u *UI) Spinner(x, y int) {
	u.Animate()
	u.Print(x, y, spinner[u.frames()%len(spinner)], Style{Color: u.Theme.Primary, Bold: true})
}
