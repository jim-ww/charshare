package ui

import (
	"bytes"
	"sync"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"
)

// Tty lets text and images reach the terminal at the same time. In between, it
// would show a frame without the images.
type Tty struct {
	tcell.Tty
	mu   sync.Mutex
	held *bytes.Buffer
}

func NewTty(tty tcell.Tty) *Tty { return &Tty{Tty: tty} }

func (t *Tty) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held != nil {
		return t.held.Write(b)
	}
	return t.Tty.Write(b)
}

func (t *Tty) hold() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held = &bytes.Buffer{}
}

// release writes everything since hold and the images as one update.
func (t *Tty) release(images string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := append(t.held.Bytes(), images...)
	t.held = nil
	begin, end := []byte(vt.PmSyncOutput.Enable()), []byte(vt.PmSyncOutput.Disable())
	if images != "" && bytes.Contains(out, begin) {
		out = bytes.ReplaceAll(bytes.ReplaceAll(out, begin, nil), end, nil)
		out = append(append(begin, out...), end...)
	}
	if len(out) > 0 {
		t.Tty.Write(out)
	}
}

// showFrame puts what was drawn on the screen.
func (u *UI) showFrame() {
	images := u.images.show()
	u.images.visible = u.images.drawn
	tty, _ := u.screen.Tty()
	if t, ok := tty.(*Tty); ok {
		t.hold()
		u.screen.Show()
		t.release(images)
		return
	}
	u.screen.Show()
	if tty != nil && images != "" {
		tty.Write([]byte(images))
	}
}
