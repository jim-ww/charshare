package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"

	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/nostr/nostrtest"
	"charshare/core/social"
	"charshare/core/store"
	"charshare/native"
)

const (
	testRelay = "wss://relay.example"
	patience  = 10 * time.Second
)

// fixture is a running app in a terminal that only exists in memory.
type fixture struct {
	*App
	t      testing.TB
	term   vt.MockTerm
	screen tcell.Screen
	ended  chan struct{}
	secret string // in the keychain
	off    bool   // the keychain
	disk   *disk
	result error // of Run, after quitting
	count  int   // of messages before a change, in a benchmark
}

// disk can be slow or broken.
type disk struct {
	store.Store
	mu      sync.Mutex
	hold    chan struct{} // if set, writing waits until it's closed
	failure error
	read    error // instead of messages
}

func (d *disk) setRead(failure error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.read = failure
}

func (d *disk) Get(key string) ([]byte, error) {
	d.mu.Lock()
	failure := d.read
	d.mu.Unlock()
	if failure != nil && strings.HasPrefix(key, store.Prefix+"chat-") {
		return nil, failure
	}
	return d.Store.Get(key)
}

func (d *disk) set(hold chan struct{}, failure error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hold, d.failure = hold, failure
}

func (d *disk) Write(b store.Batch) error {
	d.mu.Lock()
	hold, failure := d.hold, d.failure
	d.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if failure != nil {
		return failure
	}
	return d.Store.Write(b)
}

// testPlatform also returns a function that closes the data folder.
func testPlatform(relays nostrtest.Network) (api.Platform, func()) {
	platform := native.Platform(network.NewPolicy(network.Settings{Mode: network.Offline}))
	platform.Engine = nil // as it would run the Ollama of this computer
	open, closeStore := platform.OpenStore, func() {}
	platform.OpenStore = func() (store.Store, error) {
		s, err := open()
		if file, ok := s.(*store.File); ok && err == nil {
			closeStore = func() { file.Close() }
		}
		return s, err
	}
	if relays != nil {
		platform.DialRelay = relays.Dial
	}
	return platform, func() { closeStore() }
}

// prepare puts data into a new folder that the app started next uses.
func prepare(t testing.TB, mode network.Mode, change func(*api.Services)) {
	t.Helper()
	t.Setenv(store.DirEnv, t.TempDir())
	t.Setenv("HOME", t.TempDir())
	platform, closeStore := testPlatform(nil)
	s, err := api.Open(platform)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	if _, err := s.Data.UpdatePreferences(patch(map[string]any{"nostrRelays": []string{testRelay}})); err != nil {
		t.Fatal(err)
	}
	if mode != "" {
		if err := s.Vault.Set(networkKey, networkSettings{network.Settings{Mode: mode}, true}); err != nil {
			t.Fatal(err)
		}
	}
	if change != nil {
		change(s)
	}
}

func start(t testing.TB, relays nostrtest.Network) *fixture {
	t.Helper()
	if relays == nil {
		relays = nostrtest.Network{testRelay: &nostrtest.Relay{}}
	}
	term := vt.NewMockTerm(vt.MockOptSize{X: 140, Y: 60}, vt.MockOptColors(1<<24))
	f := startIn(t, term, relays)
	f.term = term
	return f
}

func startIn(t testing.TB, tty tcell.Tty, relays nostrtest.Network) *fixture {
	t.Helper()
	screen, err := tcell.NewTerminfoScreenFromTty(tty)
	if err != nil {
		t.Fatal(err)
	}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	screen.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
	f := &fixture{t: t, screen: screen, ended: make(chan struct{})}
	platform, closeStore := testPlatform(relays)
	f.disk = &disk{}
	open := platform.OpenStore
	platform.OpenStore = func() (s store.Store, err error) {
		if f.disk.Store, err = open(); err != nil {
			return nil, err
		}
		return f.disk, nil
	}
	f.App = New(screen, platform, Keychain{
		Save:   func(passphrase string) error { f.secret = passphrase; return nil },
		Saved:  func() (string, error) { return f.secret, nil },
		Forget: func() error { f.secret = ""; return nil },
		Off:    func() bool { return f.off },
		Use:    func(use bool) error { f.off, f.secret = !use, ""; return nil },
	})
	go func() {
		f.result = f.App.Run("")
		closeStore()
		screen.Fini()
		close(f.ended)
	}()
	t.Cleanup(f.quit)
	f.until(func() bool { return f.phase == ready || f.phase == locked || f.phase == waiting })
	return f
}

func (f *fixture) quit() {
	select {
	case <-f.ended:
	default:
		f.App.Do(f.App.Quit)
		<-f.ended
	}
}

// do runs a function where the app may be used.
func (f *fixture) do(run func()) {
	done := make(chan struct{})
	f.App.Do(func() { defer close(done); run() })
	select {
	case <-done:
	case <-f.ended:
		select {
		case <-done: // it was the last thing that ran
		default:
			f.t.Fatal("the app ended")
		}
	}
}

func (f *fixture) rows() (rows [][]string) {
	f.do(func() {
		w, h := f.screen.Size()
		for y := range h {
			row := make([]string, w)
			for x := 0; x < w; {
				text, _, width := f.screen.Get(x, y)
				row[x] = text
				x += max(width, 1)
			}
			rows = append(rows, row)
		}
	})
	return rows
}

func (f *fixture) text() string {
	var out strings.Builder
	for _, row := range f.rows() {
		out.WriteString(strings.TrimRight(strings.Join(row, ""), " ") + "\n")
	}
	return out.String()
}

func (f *fixture) until(ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		var done bool
		f.do(func() { done = ok() })
		if done {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("waited too long, with this on the screen:\n%s", f.text())
		}
	}
}

func (f *fixture) see(text string) {
	f.t.Helper()
	for deadline := time.Now().Add(patience); !strings.Contains(f.text(), text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("%q doesn't show up:\n%s", text, f.text())
		}
	}
}

// noticed waits for a notice, whose text may be broken into lines.
func (f *fixture) noticed(text string) {
	f.t.Helper()
	var all []string
	for deadline := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		f.do(func() {
			all = nil
			for _, n := range f.notices {
				all = append(all, n.text)
			}
		})
		if strings.Contains(strings.Join(all, "\n"), text) {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("no notice says %q, only %q:\n%s", text, all, f.text())
		}
	}
}

func (f *fixture) unsee(text string) {
	f.t.Helper()
	for deadline := time.Now().Add(patience); strings.Contains(f.text(), text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("%q doesn't go away:\n%s", text, f.text())
		}
	}
}

// find returns where the nth text is, or the last one for -1.
func (f *fixture) find(text string, nth int) (x, y int, ok bool) {
	for row, cells := range f.rows() {
		for column := range cells {
			if cells[column] != "" && strings.HasPrefix(strings.Join(cells[column:], ""), text) {
				if x, y, ok = column, row, true; nth == 0 {
					return
				}
				nth--
			}
		}
	}
	return x, y, ok && nth < 0
}

func (f *fixture) clickNth(text string, nth int) {
	f.t.Helper()
	f.see(text)
	x, y, ok := f.find(text, nth)
	if !ok {
		f.t.Fatalf("there is no %q number %d:\n%s", text, nth, f.text())
	}
	f.do(func() {
		f.App.Handle(tcell.NewEventMouse(x, y, tcell.Button1, 0), f.App.draw)
		f.App.Handle(tcell.NewEventMouse(x, y, 0, 0), f.App.draw)
	})
}

func (f *fixture) click(text string) { f.t.Helper(); f.clickNth(text, 0) }

// clickLast is for buttons of dialogs, which are named like what opened them.
func (f *fixture) clickLast(text string) { f.t.Helper(); f.clickNth(text, -1) }

// send presses a key.
func (f *fixture) send(key tcell.Key, mod tcell.ModMask) {
	f.do(func() { f.App.Handle(tcell.NewEventKey(key, "", mod), f.App.draw) })
}

// write types a text.
func (f *fixture) write(text string) {
	for _, r := range text {
		f.do(func() { f.App.Handle(tcell.NewEventKey(tcell.KeyRune, string(r), 0), f.App.draw) })
	}
}

func (f *fixture) focus(id string) {
	f.t.Helper()
	f.until(func() bool { return f.App.Reachable(id) })
	f.do(func() { f.App.Focus(id) })
}

func (f *fixture) fill(id, text string) {
	f.t.Helper()
	f.focus(id)
	f.do(func() { f.App.Handle(tcell.NewEventKey(tcell.KeyRune, "A", tcell.ModCtrl|tcell.ModShift), f.App.draw) }) // selects everything
	f.write(text)
}

// press uses a button with the keyboard.
func (f *fixture) press(id string) {
	f.t.Helper()
	f.focus(id)
	f.send(tcell.KeyEnter, 0)
}

// tap uses a button that the keyboard skips.
func (f *fixture) tap(id string) {
	f.t.Helper()
	f.do(func() {
		f.App.Press(id)
		f.App.Frame(f.App.draw)
	})
}

// combo presses a letter with Ctrl.
func (f *fixture) combo(letter string) {
	f.do(func() { f.App.Handle(tcell.NewEventKey(tcell.KeyRune, letter, tcell.ModCtrl), f.App.draw) })
}

// enter fills a field and presses Enter.
func (f *fixture) enter(id, text string) {
	f.t.Helper()
	f.fill(id, text)
	f.send(tcell.KeyEnter, 0)
}

func (f *fixture) visit(r route) { f.do(func() { f.App.visit(r) }) }

func (f *fixture) settings(tab string) { f.do(func() { f.App.openSettings(tab) }) }

// fakeAI answers "Answer 1.", "Answer 2." and so on.
type fakeAI struct {
	*httptest.Server
	mu      sync.Mutex
	prompts []string
	hold    chan struct{} // if set, answers stop halfway until it's closed
	failure int           // if set, the status of all answers
}

func newFakeAI(t testing.TB) *fakeAI {
	f := &fakeAI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		all := ""
		for _, message := range body.Messages {
			all += message.Content + "\n"
		}
		f.prompts = append(f.prompts, all)
		n, hold, failure := len(f.prompts), f.hold, f.failure
		f.mu.Unlock()
		if failure != 0 {
			http.Error(w, "broken", failure)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i, part := range []string{"Answer ", fmt.Sprint(n, ".")} {
			if i == 1 && hold != nil {
				w.(http.Flusher).Flush()
				select {
				case <-hold:
				case <-r.Context().Done():
					return
				}
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", part)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAI) fail(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure = status
}

func (f *fakeAI) use(t testing.TB, s *api.Services) {
	t.Helper()
	if _, err := s.Data.SwitchProvider(data.OpenAICompatible); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Data.UpdateProvider(patch(map[string]any{"baseUrl": f.URL + "/v1", "model": "fake", "tosAgreed": true})); err != nil {
		t.Fatal(err)
	}
}

func addCharacter(t testing.TB, s *api.Services, name string) *data.OwnCharacter {
	t.Helper()
	var d social.CharacterDraft
	d.Name, d.Description, d.Personality, d.FirstMessage, d.Language, d.CommentsEnabled = name, "A quiet elf.", "Blunt, secretly caring.", "Hi {{user}}, I'm "+name+".", "en", true
	own, err := s.Social.SaveCharacter(t.Context(), d, true)
	if err != nil {
		t.Fatal(err)
	}
	return own
}
