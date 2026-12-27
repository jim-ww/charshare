package tui

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"

	"charshare/core/api"
	"charshare/core/network"
)

// TestRandomInput looks for anything that makes the app crash or hang.
func TestRandomInput(t *testing.T) {
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		for _, name := range []string{"Aria", "Bob", "日本 👩‍👩‍👧"} {
			own := addCharacter(t, s, name)
			if _, err := s.Data.CreateChat(own.ID, name, ""); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Setenv("PATH", "") // so that it can't open a browser
	seed := uint64(time.Now().UnixNano())
	t.Log("seed", seed)
	random := rand.New(rand.NewPCG(seed, 0))
	f := start(t, nil)
	keys := []tcell.Key{
		tcell.KeyEnter, tcell.KeyEnter, tcell.KeyTab, tcell.KeyTab, tcell.KeyTab, tcell.KeyBacktab, tcell.KeyUp, tcell.KeyDown, tcell.KeyLeft, tcell.KeyRight,
		tcell.KeyEscape, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd, tcell.KeyBackspace, tcell.KeyDelete,
		tcell.KeyF1, tcell.KeyF2, tcell.KeyF3, tcell.KeyF4, tcell.KeyF5, tcell.KeyF6,
	}
	texts := []string{"a", " ", "日", "👩‍👩‍👧", "*", "{{user}}", "/", "1", "-"}
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		if random.IntN(100) == 0 {
			f.term.SetSize(vt.Coord{X: vt.Col(1 + random.IntN(160)), Y: vt.Row(1 + random.IntN(60))})
		}
		f.do(func() {
			w, h := f.screen.Size()
			var event tcell.Event
			switch n := random.IntN(20); {
			case n < 9:
				event = tcell.NewEventKey(keys[random.IntN(len(keys))], "", 0)
			case n < 10:
				event = tcell.NewEventKey(tcell.KeyLeft, "", tcell.ModAlt)
			case n < 13:
				event = tcell.NewEventKey(tcell.KeyRune, texts[random.IntN(len(texts))], 0)
			case n < 14:
				event = tcell.NewEventMouse(random.IntN(w), random.IntN(h), tcell.WheelDown, 0)
			default:
				x, y := random.IntN(w), random.IntN(h)
				f.App.Handle(tcell.NewEventMouse(x, y, tcell.Button1, 0), f.App.draw)
				event = tcell.NewEventMouse(x, y, 0, 0)
			}
			f.App.Handle(event, f.App.draw)
		})
	}
}
