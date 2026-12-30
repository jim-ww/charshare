package tui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/tty"
	"github.com/gdamore/tcell/v3/vt"

	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/store"
)

// quietTty counts what is written to a terminal, without the work of showing
// it.
type quietTty struct {
	tcell.Tty
	quiet   atomic.Bool
	written atomic.Int64
	width   atomic.Int64 // if it isn't 0
}

func (q *quietTty) WindowSize() (tty.WindowSize, error) {
	size, err := q.Tty.WindowSize()
	if width := q.width.Load(); width > 0 {
		size.Width = int(width)
	}
	return size, err
}

func (q *quietTty) Write(b []byte) (int, error) {
	q.written.Add(int64(len(b)))
	if q.quiet.Load() {
		return len(b), nil
	}
	return q.Tty.Write(b)
}

const (
	benchCharacters = 500
	benchChats      = 200
	benchMessages   = 5000
	benchResults    = 2000
	longChat        = "chat-long"
)

var prose = strings.Repeat("She *glances over*, then says: \"You came back.\" (quietly) The rain hasn't stopped for days, and the lamps burn low. ", 200)

func benchCharacter(i int, author, images string) *data.Character {
	c := &data.Character{ID: data.CharacterID(author, fmt.Sprint(i)), Version: 1, Author: author, CreatedAt: float64(i), UpdatedAt: float64(i)}
	c.Name, c.Description, c.Personality = fmt.Sprintf("Character %d", i), prose[:300+i%7*40], prose[:1500]
	c.FirstMessage, c.Language, c.Tags = "Hello.", "en", []string{"fantasy", "elf", "slow-burn"}
	c.Media = []data.Media{{URL: fmt.Sprintf("%s/%d.jpg", images, i), Type: "image"}}
	return c
}

func benchChat(id, character string, messages int) *data.Chat {
	chat := &data.Chat{ID: id, ActiveChild: map[string]string{}, CreatedAt: 1}
	chat.CharacterID, chat.Name, chat.TTSProvider = character, "Chat "+id, &data.TTSProvider{Provider: "local"}
	parent := ""
	for i := range messages {
		message := data.Message{ID: fmt.Sprintf("%s-message-%d", id, i), ParentID: data.Ref(parent), Role: data.RoleCharacter, CreatedAt: float64(i), UpdatedAt: float64(i)}
		if message.Content = fmt.Sprint(i, " ", prose[:200+i%10*150]); i%2 == 1 {
			message.Role = data.RoleUser
		}
		if chat.Messages = append(chat.Messages, message); parent == "" {
			chat.RootID = data.Ref(message.ID)
		} else {
			chat.ActiveChild[parent] = message.ID
		}
		parent = message.ID
	}
	return chat
}

// startHeavy starts the app with much more data than most people have.
func startHeavy(b *testing.B) (*fixture, *quietTty) {
	b.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 1024, 1536))
	for y := range 1536 {
		for x := range 1024 {
			picture.SetRGBA(x, y, color.RGBA{uint8(x / 4), uint8(y / 6), uint8(x * y >> 12), 255})
		}
	}
	var file bytes.Buffer
	if err := jpeg.Encode(&file, picture, nil); err != nil {
		b.Fatal(err)
	}
	images := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(file.Bytes()) }))
	b.Cleanup(images.Close)
	author := strings.Repeat("ab", 32)
	prepare(b, network.Download, func(s *api.Services) {
		characters, chats := map[string]any{}, map[string]any{}
		for i := range benchCharacters {
			c := benchCharacter(i, author, images.URL)
			characters[c.ID] = data.SavedCharacter{Character: c}
		}
		for i := range benchChats {
			chat := benchChat(fmt.Sprintf("chat-%d", i), data.CharacterID(author, fmt.Sprint(i)), 50)
			chats[chat.ID] = chat
		}
		chats[longChat] = benchChat(longChat, data.CharacterID(author, "0"), benchMessages)
		for key, value := range map[string]any{"saved-characters": characters, "chats": chats} {
			if err := s.Vault.Set(store.Prefix+key, value); err != nil {
				b.Fatal(err)
			}
		}
	})
	tty := &quietTty{Tty: vt.NewMockTerm(vt.MockOptSize{X: 140, Y: 60}, vt.MockOptColors(1<<24))}
	f := startIn(b, tty, nil)
	tty.quiet.Store(true)
	f.until(func() bool { return !f.browser.loading })
	f.do(func() {
		if len(f.saved) != benchCharacters || len(f.list) != benchChats+1 {
			b.Errorf("%d characters and %d chats", len(f.saved), len(f.list))
		}
		for i := range benchResults {
			f.browser.network = append(f.browser.network, benchCharacter(i, strings.Repeat("cd", 32), images.URL+"/network"))
		}
	})
	return f, tty
}

// BenchmarkKeys measures from a key press to the finished frame.
func BenchmarkKeys(b *testing.B) {
	f, tty := startHeavy(b)
	letter := func(text string) *tcell.EventKey { return tcell.NewEventKey(tcell.KeyRune, text, 0) }
	key := func(key tcell.Key) *tcell.EventKey { return tcell.NewEventKey(key, "", 0) }
	ctrl := func(text string) *tcell.EventKey { return tcell.NewEventKey(tcell.KeyRune, text, tcell.ModCtrl) }
	long := prose[:20_000]
	typing := []tcell.Event{letter("a"), letter("b"), letter(" "), key(tcell.KeyBackspace), key(tcell.KeyBackspace), key(tcell.KeyBackspace)}
	chat := route{page: "chats", id: longChat}
	compose := func(draft string, normal bool) func() {
		return func() {
			f.chats[longChat].Draft = draft
			f.Focus(composerID)
			f.CursorToEnd(composerID)
			if normal {
				f.Normal()
			}
		}
	}
	describe := func(normal bool) func() {
		return func() {
			f.page.(*formPage).fields.Description = long
			f.Focus("form/description")
			f.CursorToEnd("form/description")
			if normal {
				f.Normal()
			}
		}
	}
	nothing := func() {}
	sixels := func(use bool) func() {
		return func() {
			if f.SixelCell.W, f.SixelCell.H = 0, 0; use {
				f.SixelCell.W, f.SixelCell.H = 10, 20
			}
		}
	}
	for _, bench := range []struct {
		name    string
		at      route
		prepare func()
		events  []tcell.Event
	}{
		{"cards-sixel", route{page: "characters"}, sixels(true), []tcell.Event{letter("j"), letter("j"), letter("j"), letter("k"), letter("k"), letter("l")}},
		{"cards", route{page: "characters"}, sixels(false), []tcell.Event{letter("j"), letter("j"), letter("j"), letter("k"), letter("k"), letter("l")}},
		{"search", route{page: "characters"}, func() { f.Focus("nav/search") }, typing},
		{"character", route{page: "character", id: data.CharacterID(strings.Repeat("ab", 32), "0")}, nothing, []tcell.Event{letter("j"), letter("k")}},
		{"chats", route{page: "chats"}, nothing, []tcell.Event{letter("j"), letter("j"), letter("k")}},
		{"messages", chat, compose("", false), []tcell.Event{ctrl("k"), ctrl("k"), ctrl("k"), ctrl("j")}},
		{"composer", chat, compose("", false), typing},
		{"composer-long", chat, compose(long, false), typing},
		{"composer-vim", chat, compose(long, true), []tcell.Event{letter("b"), letter("b"), letter("k"), letter("w"), letter("j"), letter("e")}},
		{"form", route{page: "new"}, func() { f.Focus("form/name") }, typing},
		{"form-long", route{page: "new"}, describe(false), typing},
		{"form-vim", route{page: "new"}, describe(true), []tcell.Event{letter("b"), letter("b"), letter("k"), letter("w"), letter("j"), letter("e")}},
		{"settings", route{page: "characters"}, func() { f.openSettings("general") }, []tcell.Event{key(tcell.KeyDown), key(tcell.KeyUp)}},
		{"help", route{page: "characters"}, f.help, []tcell.Event{key(tcell.KeyDown), key(tcell.KeyUp)}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			f.do(func() { f.menu, f.dialogs = nil, nil; f.App.visit(bench.at) })
			f.until(func() bool { return bench.at.id != longChat || f.chats[longChat] != nil })
			f.do(bench.prepare)
			b.ReportAllocs()
			f.do(func() {
				for _, event := range bench.events {
					f.Handle(event, f.draw)
				}
				i, before := 0, tty.written.Load()
				longest := time.Duration(0)
				for b.Loop() {
					start := time.Now()
					f.Handle(bench.events[i%len(bench.events)], f.draw)
					longest = max(longest, time.Since(start))
					i++
				}
				b.ReportMetric(float64(longest.Microseconds())/1000, "longest-ms/op")
				b.ReportMetric(float64(tty.written.Load()-before)/float64(b.N), "written/op")
			})
			f.do(func() {
				if page, ok := f.page.(*formPage); ok {
					page.saved = page.snapshot()
				}
			})
		})
	}
}

// BenchmarkReply measures the frame for each part of an answer.
func BenchmarkReply(b *testing.B) {
	f, tty := startHeavy(b)
	f.openChatPage(longChat)
	f.do(func() {
		id, text := f.chats[longChat].Messages[benchMessages-1].ID, ""
		b.ReportAllocs()
		before := tty.written.Load()
		for b.Loop() {
			if text += "word "; len(text) > 4000 {
				text = ""
			}
			f.streaming[id] = text
			f.showText(f.chats[longChat], id, text)
			f.Frame(f.draw)
		}
		b.ReportMetric(float64(tty.written.Load()-before)/float64(b.N), "written/op")
		delete(f.streaming, id)
	})
}

// BenchmarkOpenChat goes back and forth between two chats.
func BenchmarkOpenChat(b *testing.B) {
	f, _ := startHeavy(b)
	for b.Loop() {
		for _, id := range []string{longChat, "chat-1"} {
			f.openChatPage(id)
			f.do(func() { f.Frame(f.draw) })
		}
	}
}

func (f *fixture) openChatPage(id string) {
	f.visit(route{page: "chats", id: id})
	f.until(func() bool { return f.chats[id] != nil })
}

// BenchmarkResize draws the long chat in two widths.
func BenchmarkResize(b *testing.B) {
	f, tty := startHeavy(b)
	f.openChatPage(longChat)
	f.do(func() {
		for b.Loop() {
			for _, width := range []int{120, 140} {
				tty.width.Store(int64(width))
				f.screen.Sync()
				f.Handle(tcell.NewEventResize(width, 60), f.draw)
			}
		}
	})
}

// BenchmarkBrowse goes down through all pictures, and reports what is left in
// memory then.
func BenchmarkBrowse(b *testing.B) {
	for _, sixels := range []bool{false, true} {
		b.Run(fmt.Sprintf("sixels=%v", sixels), func(b *testing.B) {
			f, _ := startHeavy(b)
			if sixels {
				f.do(func() { f.SixelCell.W, f.SixelCell.H = 10, 20 })
			}
			f.visit(route{page: "characters"})
			longest, before := time.Duration(0), runtime.NumGoroutine()
			for b.Loop() {
				for range 600 {
					f.do(func() {
						start := time.Now()
						f.Handle(tcell.NewEventKey(tcell.KeyRune, "j", 0), f.draw)
						longest = max(longest, time.Since(start))
					})
					time.Sleep(10 * time.Millisecond)
				}
			}
			time.Sleep(2 * time.Second)
			runtime.GC()
			var memory runtime.MemStats
			runtime.ReadMemStats(&memory)
			b.ReportMetric(float64(longest.Microseconds())/1000, "longest-ms/op")
			b.ReportMetric(float64(memory.HeapAlloc>>20), "heap-MB/op")
			b.ReportMetric(float64(runtime.NumGoroutine()-before), "goroutines/op")
		})
	}
}

// BenchmarkChanges measures how long a change to the long chat keeps everything
// else waiting, and when it can be seen.
func BenchmarkChanges(b *testing.B) {
	f, _ := startHeavy(b)
	server := newFakeAI(b)
	server.use(b, f.Services)
	f.do(func() {
		if _, _, err := f.Data.AddReply(longChat, longChat+"-message-4998", data.RoleUser, "Another version"); err != nil {
			b.Error(err)
		}
		f.preferences, _ = f.Data.Preferences()
		f.useNetwork(networkSettings{network.Settings{Mode: network.Full}, true})
	})
	f.openChatPage(longChat)
	path := func() []data.Message { return f.chats[longChat].ActivePath() }
	last := func() data.Message { return path()[len(path())-1] }
	press := func(before data.Message, name string) {
		f.Press("chat/message/" + before.ID + "/" + name)
		f.Frame(f.draw)
	}
	other := func(before data.Message) bool { return last().ID != before.ID }
	for _, bench := range []struct {
		name    string
		prepare func()
		change  func(before data.Message)
		shown   func(before data.Message) bool
	}{
		{"version", nil, func(before data.Message) {
			if before.Content == "Another version" {
				press(before, "previous")
			} else {
				press(before, "next")
			}
		}, other},
		{"edit", func() {
			message := last()
			f.startEditing(f.chats[longChat], &message)
			f.chats[longChat].EditingDraft += "."
			f.updateChatSoon(longChat, "editing_draft", f.chats[longChat].EditingDraft)
		}, func(data.Message) {
			f.Press("chat/edit/save")
			f.Frame(f.draw)
		}, func(before data.Message) bool { return last().Content != before.Content }},
		{"send", func() { f.chats[longChat].Draft = "Hello"; f.Focus(composerID) },
			func(data.Message) { f.Handle(tcell.NewEventKey(tcell.KeyEnter, "", 0), f.draw) },
			func(data.Message) bool { all := path(); return len(all) > f.count && all[f.count].Content == "Hello" }},
		{"regenerate", nil, func(before data.Message) { press(before, "again") }, other},
		{"delete", func() { press(last(), "delete") }, func(data.Message) { f.Press("confirm/yes"); f.Frame(f.draw) }, other},
	} {
		b.Run(bench.name, func(b *testing.B) {
			var blocked, shown time.Duration
			for b.Loop() {
				f.until(func() bool { return len(f.generating) == 0 })
				f.changes.wait()
				f.do(func() {})
				if bench.prepare != nil {
					f.do(bench.prepare)
					f.changes.wait()
					f.do(func() {})
				}
				var before data.Message
				start := time.Now()
				f.do(func() {
					before, f.count = last(), len(path())
					start = time.Now()
					bench.change(before)
					blocked += time.Since(start)
				})
				f.until(func() bool { return bench.shown(before) })
				shown += time.Since(start)
			}
			b.ReportMetric(float64(blocked.Microseconds())/1000/float64(b.N), "blocked-ms/op")
			b.ReportMetric(float64(shown.Microseconds())/1000/float64(b.N), "shown-ms/op")
		})
	}
}
