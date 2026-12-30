package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	_ "golang.org/x/image/webp"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/tui/ui"
)

const (
	maxImageBytes  = 30 << 20
	maxImagePixels = 60_000_000
	maxCacheBytes  = 256 << 20
	parallelImages = 6
	maxWaiting     = 200
	imageTimeout   = time.Minute
)

// pictures loads images and keeps the ones that were used last.
type pictures struct {
	app     *App
	byURL   map[string]*picture
	clock   int
	waiting []*picture // to be loaded
	loading int
}

type picture struct {
	*ui.Picture       // nil until it's loaded
	err         error // why it can't be
	used        int
	address     string
	load        func()
}

// get starts loading an image if it hasn't been yet.
func (p *pictures) get(address string) *picture {
	if p.clock++; p.clock%5000 == 0 {
		p.shrink() // as more sizes of them have been drawn since
	}
	if known := p.byURL[address]; known != nil {
		known.used = p.clock
		return known
	}
	if p.byURL == nil {
		p.byURL = map[string]*picture{}
	}
	entry := &picture{used: p.clock}
	p.byURL[address] = entry
	a, client := p.app, p.app.policy.Client(network.Read)
	entry.load = func() {
		fetched(a, func(ctx context.Context) (*ui.Picture, error) {
			ctx, cancel := context.WithTimeout(ctx, imageTimeout)
			defer cancel()
			return loadPicture(ctx, client, address)
		}, func(loaded *ui.Picture, err error) {
			p.loading--
			if entry.Picture, entry.err = loaded, err; err == nil {
				p.shrink()
			}
			p.next()
		})
	}
	entry.address = address
	p.waiting = append(p.waiting, entry)
	p.next()
	return entry
}

// next loads the images first that were on the screen last. Those that many
// others have been scrolled past since are left out.
func (p *pictures) next() {
	if len(p.waiting) > maxWaiting {
		slices.SortFunc(p.waiting, func(x, y *picture) int { return y.used - x.used })
		for _, entry := range p.waiting[maxWaiting/2:] {
			p.forget(entry.address)
		}
		p.waiting = p.waiting[:maxWaiting/2]
	}
	for p.loading < parallelImages && len(p.waiting) > 0 {
		at := 0
		for i, entry := range p.waiting {
			if entry.used > p.waiting[at].used {
				at = i
			}
		}
		entry := p.waiting[at]
		p.waiting = slices.Delete(p.waiting, at, at+1)
		p.loading++
		entry.load()
	}
}

// complete is whether an address can be loaded, as opposed to one that is
// only typed in part.
func complete(address string) bool {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	at := strings.LastIndexByte(host, '.')
	return host == "localhost" || strings.Contains(host, ":") || at > 0 && at < len(host)-1
}

// shrink drops the images that weren't used for the longest time.
func (p *pictures) shrink() {
	size := 0
	for _, entry := range p.byURL {
		if entry.Picture != nil {
			size += entry.Bytes()
		}
	}
	for size > maxCacheBytes {
		oldest := ""
		for address, entry := range p.byURL {
			if entry.Picture != nil && (oldest == "" || entry.used < p.byURL[oldest].used) {
				oldest = address
			}
		}
		if oldest == "" || p.byURL[oldest].used == p.clock {
			return
		}
		size -= p.byURL[oldest].Bytes()
		delete(p.byURL, oldest)
	}
}

func (p *pictures) forget(address string) { delete(p.byURL, address) }

// retry loads all images again that failed.
func (p *pictures) retry() {
	for address, entry := range p.byURL {
		if entry.err != nil {
			delete(p.byURL, address)
		}
	}
}

func loadPicture(ctx context.Context, client *http.Client, address string) (*ui.Picture, error) {
	source, err := loadImage(ctx, client, address)
	if err != nil {
		content, missing := readImageBackup(address)
		if missing != nil {
			return nil, err
		}
		if source, err = decodeImage(content); err != nil {
			return nil, err
		}
	}
	return ui.NewPicture(source), nil
}

func loadImage(ctx context.Context, client *http.Client, address string) (image.Image, error) {
	content, err := loadBytes(ctx, client, address)
	if err != nil {
		return nil, err
	}
	return decodeImage(content)
}

func decodeImage(content []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxImagePixels/config.Height {
		return nil, errors.New("the image is too large")
	}
	source, _, err := image.Decode(bytes.NewReader(content))
	return source, err
}

func loadBytes(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(address, "data:"); ok {
		kind, content, _ := strings.Cut(rest, ",")
		if strings.HasSuffix(kind, ";base64") {
			return base64.StdEncoding.DecodeString(content)
		}
		text, err := url.PathUnescape(content)
		return []byte(text), err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", response.Status)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, maxImageBytes+1))
	if err == nil && len(content) > maxImageBytes {
		err = errors.New("the image is too large")
	}
	return content, err
}

// isImageAddress reports whether a text can be the address of an image.
func isImageAddress(text string) bool {
	if strings.HasPrefix(text, "data:image/") {
		return strings.Contains(text, ",")
	}
	address, err := url.Parse(text)
	return err == nil && (address.Scheme == "http" || address.Scheme == "https") && address.Hostname() != "" && !strings.ContainsAny(text, " \n\t")
}

func firstImage(media []data.Media) string {
	for _, m := range media {
		if m.Type != "video" {
			return m.URL
		}
	}
	return ""
}

func initial(name string) string {
	for _, r := range strings.ToUpper(ui.OneLine(name)) {
		return string(r)
	}
	return "?"
}

const avatarWidth, avatarHeight = 4, 2

func (a *App) avatar(x, y int, name, address string) {
	r := ui.Rect{X: x, Y: y, W: avatarWidth, H: avatarHeight}
	if address != "" {
		if p := a.pictures.get(address); p.err == nil {
			a.Image(r, p.Picture, true, a.Theme.Neutral)
			return
		}
	}
	a.Fill(r, a.Theme.Neutral)
	a.Print(x+1, y, initial(name), ui.Style{Color: a.Theme.NeutralContent, Bold: true})
}

// openURL shows something in the browser of the user.
func (a *App) openURL(address string) {
	if err := a.policy.Allow(network.Read); err != nil {
		a.notifyError(err)
		return
	}
	if parsed, err := url.Parse(address); err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return
	}
	command := exec.Command("xdg-open", address)
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", address)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	}
	if err := command.Start(); err != nil {
		a.notify(address, noticeInfo, 0)
		return
	}
	go command.Wait()
}

type viewer struct {
	media  []data.Media
	name   string
	index  int
	cover  bool // cut off what doesn't fit
	press  func()
	change func(index int)
}

// viewer shows one of a character's images, with a row below to switch
// between them if there are more.
func (a *App) viewer(id string, r ui.Rect, v viewer) {
	t := a.Theme
	count := len(v.media)
	if count == 0 {
		a.Fill(r, t.Base300)
		a.Print(r.X+r.W/2, r.Y+r.H/2, initial(v.name), ui.Style{Color: t.Faint(), Bold: true})
		return
	}
	v.index = min(max(v.index, 0), count-1)
	focused, pressed := a.Pressable(id, r)
	if focused {
		a.Explain(id, m("char_image_viewer_toggle_size", "name", v.name))
	}
	if focused && count > 1 {
		switch {
		case v.index > 0 && a.Key(tcell.KeyLeft, 0):
			v.change(v.index - 1)
		case v.index < count-1 && a.Key(tcell.KeyRight, 0):
			v.change(v.index + 1)
		case a.Key(tcell.KeyHome, 0):
			v.change(0)
		case a.Key(tcell.KeyEnd, 0):
			v.change(count - 1)
		}
	}
	image := r
	if count > 1 || focused {
		image.H--
		bar := ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}
		a.Fill(bar, t.Base300)
		position := fmt.Sprintf("%d/%d", v.index+1, count)
		look := ui.Style{Color: t.BaseContent}
		if focused {
			position, look = "● "+position+" ●", ui.Style{Color: t.Primary, Bold: true}
		}
		a.Print(bar.X+(bar.W-ui.Width(position))/2, bar.Y, position, look)
		if v.index > 0 && a.Button(id+"/previous", ui.Rect{X: bar.X, Y: bar.Y, W: 3, H: 1}, "‹", ui.Plain) {
			v.change(v.index - 1)
		}
		if v.index < count-1 && a.Button(id+"/next", ui.Rect{X: bar.X + bar.W - 3, Y: bar.Y, W: 3, H: 1}, "›", ui.Plain) {
			v.change(v.index + 1)
		}
	}
	current := v.media[v.index]
	c := &ui.Column{UI: a.UI, X: image.X + 1, Y: image.Y + max(image.H/2-1, 0), W: image.W - 2}
	if current.Type == "video" {
		a.Fill(image, t.Base300)
		c.Label("▶ " + m("char_form_media_type_video"))
		if a.Button(id+"/open", ui.Rect{X: c.X, Y: c.Y, W: min(ui.ButtonWidth(m("tui_open_browser")), c.W), H: 1}, m("tui_open_browser"), ui.Primary) || pressed {
			a.openURL(current.URL)
		}
		return
	}
	p := a.pictures.get(current.URL)
	switch {
	case p.err != nil:
		a.Fill(image, t.Base300)
		text := m("char_image_viewer_load_failed")
		if network.IsBlocked(p.err) {
			text = m("tui_image_blocked")
		}
		c.Faint("⚠ " + text)
		if a.Button(id+"/reload", ui.Rect{X: c.X, Y: c.Y, W: min(ui.ButtonWidth(m("char_image_viewer_reload")), c.W), H: 1}, m("char_image_viewer_reload"), ui.Plain) || pressed {
			a.pictures.forget(current.URL)
		}
	case p.Picture == nil:
		a.Fill(image, t.Base300)
		a.Spinner(image.X+image.W/2, image.Y+image.H/2)
	default:
		a.Image(image, p.Picture, v.cover, t.Base300)
		if pressed && v.press != nil {
			v.press()
		}
	}
}

// viewerDialog shows an image as large as possible.
type viewerDialog struct {
	app *App
	viewer
}

func (a *App) enlarge(v viewer) {
	d := &viewerDialog{a, v}
	change := v.change
	d.change = func(index int) {
		d.index = index
		change(index)
	}
	d.press = func() { a.close(d) }
	d.cover = false
	a.dialogs = append(a.dialogs, d)
}

func (d *viewerDialog) draw() {
	a := d.app
	screen := a.Screen()
	screen.H-- // images can't cover the last row
	a.Popup(screen, true, func() {
		a.Fill(screen, a.Theme.Base100)
		view := screen
		if len(d.media) > 1 {
			const w, h = 8, 4
			view.H -= h
			shown := max(min((screen.W-2)/w, len(d.media)), 1)
			first := min(max(d.index-shown/2, 0), len(d.media)-shown)
			x := (screen.W - shown*w) / 2
			for i := first; i < first+shown; i++ {
				r := ui.Rect{X: x + (i-first)*w, Y: screen.H - h, W: w - 1, H: h - 1}
				if a.Clicked(r) {
					d.change(i)
				}
				if d.media[i].Type == "video" {
					a.Fill(r, a.Theme.Base300)
					a.Print(r.X+r.W/2, r.Y+1, "▶", ui.Style{Color: a.Theme.BaseContent})
				} else {
					a.Image(r, a.pictures.get(d.media[i].URL).Picture, true, a.Theme.Base300)
				}
				if i == d.index {
					a.Print(r.X, r.Y+h-1, strings.Repeat("▔", r.W), ui.Style{Color: a.Theme.Primary})
				}
			}
		}
		if a.Button("viewer/close", ui.Rect{X: screen.W - 3, W: 3, H: 1}, "✕", ui.Plain) || a.Key(tcell.KeyEscape, 0) {
			a.close(d)
		}
		view.Y, view.H = 1, view.H-1
		a.viewer("viewer", view, d.viewer)
	})
}
