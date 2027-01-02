// Package tui is the app for the terminal. It follows the web app's UI, in
// frontend/src, and shares its texts and themes.
package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v3"

	"charshare/core/ai"
	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/share"
	"charshare/core/social"
	"charshare/core/store"
	"charshare/frontend/messages"
	"charshare/native"
	"charshare/tui/ui"
)

var m = messages.Get

// App is only used by the goroutine that draws, except for its services. Work
// in the background gives its results to Do.
type App struct {
	*ui.UI
	*api.Services
	platform api.Platform
	policy   *network.Policy
	keychain Keychain
	images   *http.Client // shared, so that connections are used again
	// keychainOff is what the keychain says, which is asked at the start.
	keychainOff bool

	ctx         context.Context // ends when the app does
	stop        context.CancelFunc
	writes      context.Context // ends some time after that
	stopWrites  context.CancelFunc
	unseen      failures
	changes     queue          // to saved data, in order
	savingChats map[string]int // changes that aren't in the data yet, by chat
	unfinished  sync.WaitGroup // being written, or saved

	phase      phase
	converting time.Time // since when chats of an older version are, if they are
	failure    string
	unlock     unlockForm
	about      aboutPage

	history      []route
	at           int // in history
	page         page
	dialogs      []dialog
	notices      []*notice
	noticeRows   int       // above the page
	backupNotice *notice   // asks to back up a new account
	menu         *settings // nil when closed
	settingsTab  string    // shown last

	preferences     *data.Preferences
	preferenceEdits int // still being saved
	network         networkSettings
	view            viewSettings
	account         *data.Account
	profileSynced   bool
	stopProfile     context.CancelFunc

	list          map[string]*data.ChatSummary
	chats         map[string]*data.Chat // with messages: the open one, and those with something going on
	chatFailures  map[string]error      // why chats can't be opened
	chatOrder     []string              // as added
	groups        []chatGroup           // for chatGroups
	chatsReady    bool
	unsaved       map[string]map[string]any // fields of chats that are newer here
	unsavedTimer  *time.Timer
	streaming     map[string]string // the text so far of messages being written
	generating    map[string]*generation
	chatErrors    map[string]*aiProblem
	setup         *aiSetup
	aiNeeded      bool            // the user has yet to choose an AI
	aiNeed        aiNeed          // what aiNeeded is about
	expandedChats map[string]bool // characters with all their chats shown
	bubbles       map[bubbleKey]*bubble
	conversations map[string]*conversation // by chat

	personas        []*data.Persona
	own             []*data.OwnCharacter
	saved           []*data.SavedCharacter
	charactersReady bool
	cache           map[string]*data.Character // of others, that chats refer to
	loads           map[string]*characterLoad

	names          map[string]string // usernames by public key
	followed       map[string]bool
	followedFor    string // the account that followed is about
	followedChange int
	likes          map[string]social.Likes
	counts         map[*data.Character]characterTokens

	browser     browser
	pictures    pictures
	imageBackup imageBackup
}

// Keychain remembers the passphrase of encrypted data.
type Keychain struct {
	Save   func(passphrase string) error
	Saved  func() (string, error)
	Forget func() error
	Off    func() bool // the user doesn't want it to be used
	Use    func(bool) error
}

type phase int

const (
	opening phase = iota
	failed
	waiting // for another app to close
	locked
	ready
)

// page is what is shown below the navigation bar.
type page interface {
	draw(r ui.Rect)
	// leave is called when another page replaces it.
	leave()
}

// guarded pages can ask the user before they are left.
type guarded interface {
	mayLeave(leave func()) bool
}

// route says which page to show, like the address in a browser.
type route struct {
	page  string
	id    string
	query string
	tags  string
}

func New(screen tcell.Screen, platform api.Platform, keychain Keychain) *App {
	a := &App{
		UI: ui.New(screen), platform: platform, policy: platform.Network, keychain: keychain,
		images: platform.Network.Client(network.Read),
	}
	a.savingChats = map[string]int{}
	a.reset()
	a.changes.wake = sync.NewCond(&a.changes.mu)
	go a.changes.run()
	return a
}

// Run shows the app until the user quits, starting at a link to a chat or
// character if there is one. It returns what couldn't be saved in the end.
func (a *App) Run(link string) error {
	a.start(link)
	a.UI.Run(a.draw)
	return a.finish()
}

func (a *App) start(link string) {
	if id := share.CharacterID(link); id != "" {
		a.history[a.at] = route{page: "character", id: id}
		link = ""
	}
	if _, encoded, ok := strings.Cut(link, "d="); ok {
		link = encoded
	}
	if link != "" {
		a.history[a.at] = route{page: "shared", id: link}
	}
	a.open()
}

// writeTime is how long quitting waits for what needs the network.
const writeTime = 10 * time.Second

// finish saves what is left.
func (a *App) finish() error {
	a.saveUnsaved()
	for _, g := range a.generating {
		g.cancel()
	}
	a.stop()
	defer time.AfterFunc(writeTime, a.stopWrites).Stop()
	a.Discard()
	a.unfinished.Wait()
	a.changes.wait()
	return a.unseen.left()
}

// queue runs functions one after the other.
type queue struct {
	mu      sync.Mutex
	wake    *sync.Cond
	waiting []func()
	busy    bool
}

func (q *queue) add(f func()) {
	q.mu.Lock()
	q.waiting = append(q.waiting, f)
	q.mu.Unlock()
	q.wake.Broadcast()
}

func (q *queue) run() {
	q.mu.Lock()
	for {
		for len(q.waiting) == 0 {
			q.busy = false
			q.wake.Broadcast()
			q.wake.Wait()
		}
		f := q.waiting[0]
		q.waiting = q.waiting[1:]
		q.busy = true
		q.mu.Unlock()
		f()
		q.mu.Lock()
	}
}

func (q *queue) wait() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.busy || len(q.waiting) > 0 {
		q.wake.Wait()
	}
}

// settled returns a function that waits for the changes made until now.
func (a *App) settled() (wait func()) {
	done := make(chan struct{})
	a.changes.add(func() { close(done) })
	return func() { <-done }
}

// failures are errors that the user hasn't seen yet.
type failures struct {
	mu  sync.Mutex
	all map[*error]bool
}

// add returns a function to call when the user gets to see it.
func (f *failures) add(err error) (seen func()) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, data.ErrChatNotFound) {
		return func() {}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all == nil {
		f.all = map[*error]bool{}
	}
	f.all[&err] = true
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.all, &err)
	}
}

func (f *failures) left() (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for each := range f.all {
		err = errors.Join(err, *each)
	}
	return err
}

// stored reads or changes saved data in the background, one call at a time.
func stored[T any](a *App, work func() (T, error), done func(T, error)) {
	a.changes.add(func() {
		out, err := work()
		seen := a.unseen.add(err)
		a.Do(func() { seen(); done(out, err) })
	})
}

// save is for changes of which only a failure matters.
func (a *App) save(change func() error, done func()) {
	stored(a, func() (struct{}, error) { return struct{}{}, change() }, func(_ struct{}, err error) {
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
		} else if done != nil {
			done()
		}
	})
}

// fetched works in the background without holding up anything else.
func fetched[T any](a *App, work func(context.Context) (T, error), done func(T, error)) {
	ctx := a.ctx
	go func() {
		out, err := work(ctx)
		a.Do(func() { done(out, err) })
	}()
}

// written is like fetched, for what must not be cut off by quitting.
func written[T any](a *App, work func(context.Context) (T, error), done func(T, error)) {
	ctx := a.writes
	a.unfinished.Add(1)
	go func() {
		defer a.unfinished.Done()
		out, err := work(ctx)
		seen := a.unseen.add(err)
		a.Do(func() { seen(); done(out, err) })
	}()
}

func (a *App) open() {
	if a.phase != waiting {
		a.phase = opening
	}
	fail := func(err error) {
		a.phase, a.failure = failed, m("storage_open_failed", "message", err.Error())
	}
	stored(a, func() (bool, error) {
		if a.Services == nil {
			services, err := api.Open(a.platform)
			if err != nil {
				return false, err
			}
			a.Services = services
		}
		status, err := a.Vault.Status()
		if err != nil || !status.Locked {
			return false, err
		}
		if saved, err := a.keychain.Saved(); err == nil && saved != "" && a.Vault.Unlock(saved) == nil {
			return false, nil
		}
		return true, nil
	}, func(isLocked bool, err error) {
		a.keychainOff = a.keychain.Off()
		switch {
		case errors.Is(err, store.ErrInUse):
			a.phase = waiting
			time.AfterFunc(time.Second, func() { a.Do(a.open) })
		case err != nil:
			fail(err)
		case isLocked:
			a.phase, a.unlock = locked, unlockForm{remember: native.Remembering()}
			a.Focus("unlock/passphrase")
		default:
			a.load(fail)
		}
	})
}

// load gets everything that the UI shows from the data.
func (a *App) load(fail func(error)) {
	type loaded struct {
		preferences *data.Preferences
		network     networkSettings
		view        viewSettings
		chats       []*data.ChatSummary
		damaged     []string
		personas    []*data.Persona
		own         []*data.OwnCharacter
		saved       []*data.SavedCharacter
		account     data.Account
	}
	stored(a, func() (l loaded, err error) {
		if l.preferences, err = a.Data.Preferences(); err != nil {
			return
		}
		if l.network, err = a.loadNetwork(); err != nil {
			return
		}
		if _, err = a.Vault.Get(viewKey, &l.view); err != nil {
			return
		}
		if l.account, err = a.Data.Identity(); err != nil {
			return
		}
		if l.own, err = a.Data.OwnCharacters(); err != nil {
			return
		}
		if l.saved, err = a.Data.SavedCharacters(); err != nil {
			return
		}
		if l.personas, err = a.Data.Personas(); err != nil {
			return
		}
		if keys, err := a.Vault.Keys(); err == nil && slices.Contains(keys, data.OldChatsKey) {
			since := time.Now()
			a.Do(func() { a.converting = since })
			defer a.Do(func() { a.converting = time.Time{} })
		}
		l.chats, l.damaged, err = a.Data.ChatList()
		return
	}, func(l loaded, err error) {
		if err != nil {
			fail(err)
			return
		}
		a.phase = ready
		a.preferences, a.personas, a.saved, a.own = l.preferences, l.personas, l.saved, l.own
		a.Theme = ui.FindTheme(l.preferences.Theme)
		a.showChats(l.chats)
		a.chatsReady, a.charactersReady = true, true
		if len(l.damaged) > 0 {
			a.notify(m("chats_damaged", "count", fmt.Sprint(len(l.damaged))), noticeWarning, 0)
		}
		a.useNetwork(l.network)
		a.useView(l.view)
		if a.route().page == "" {
			a.history[a.at] = a.startRoute()
		}
		a.showAccount(l.account)
		a.syncCharacters()
		if !l.network.Chosen {
			a.dialogs = append(a.dialogs, &networkDialog{app: a, choice: l.network})
		}
		if form, ok := a.page.(*formPage); !ok || !form.ready { // which may have unsaved changes
			a.showRoute()
		}
		if a.menu != nil { // after a change of data
			a.menu.load()
		}
	})
}

func (a *App) route() route { return a.history[a.at] }

// visit goes to a page, unless the user wants to stay.
func (a *App) visit(r route) {
	a.leave(func() {
		if a.route() == r {
			a.showRoute()
			return
		}
		a.history = append(a.history[:a.at+1], r)
		a.at++
		a.showRoute()
	})
}

// replace is like visit, without a way back to the current page.
func (a *App) replace(r route) {
	a.history[a.at] = r
	a.showRoute()
}

func (a *App) step(by int) {
	if to := a.at + by; to >= 0 && to < len(a.history) {
		a.leave(func() {
			a.at = to
			a.showRoute()
		})
	}
}

func (a *App) leave(leave func()) {
	if page, ok := a.page.(guarded); ok && !page.mayLeave(leave) {
		return
	}
	leave()
}

func (a *App) showRoute() {
	if a.page != nil {
		a.page.leave()
	}
	a.FocusHome()
	r := a.route()
	if r.page == "chats" {
		a.openChat(r.id)
	} else {
		a.openChat("")
	}
	a.rememberRoute(r)
	switch r.page {
	case "about":
		a.page = &a.about
		a.about.app = a
	case "legal", "license":
		a.page = &textPage{app: a, name: r.page}
	case "characters":
		a.browser.show(r)
		a.page = &a.browser
	case "character":
		a.page = newCharacterPage(a, r.id)
	case "new":
		a.page = newFormPage(a, "")
	case "edit":
		a.page = newFormPage(a, r.id)
	case "shared":
		a.page = newSharedPage(a, r.id)
	default:
		a.page = newChatPage(a, r.id, r.query == "pick")
	}
}

// refresh loads the current page's content from the network again.
func (a *App) refresh() {
	a.syncCharacters()
	a.followedFor = ""
	a.browser.loaded = false
	clear(a.browser.unnamed)
	maps.DeleteFunc(a.names, func(_, name string) bool { return name == "" }) // which may have been unreachable
	a.loadFollowed()
	if r := a.route(); r.page == "characters" {
		a.browser.search()
	} else if _, ok := a.page.(guarded); !ok { // which may have unsaved changes
		a.showRoute()
	}
}

func (a *App) draw() {
	screen := a.Screen()
	if screen.H < 5 || screen.W < 20 {
		a.Print(0, 0, m("tui_too_small"), ui.Style{Color: a.Theme.BaseContent})
		return
	}
	notices, rows := a.shownNotices()
	a.Below, a.noticeRows = 1, rows
	if a.InModal() {
		a.Below, a.noticeRows = 1+rows, 0
	}
	switch a.phase {
	case opening:
		a.Spinner(screen.W/2-1, screen.H/2)
		if !a.converting.IsZero() && time.Since(a.converting) > 300*time.Millisecond {
			text := ui.Truncate(m("tui_converting"), screen.W-2)
			a.Print((screen.W-ui.Width(text))/2, screen.H/2+2, text, ui.Style{Color: a.Theme.BaseContent})
		}
	case failed:
		c := a.Column(ui.Rect{X: 2, Y: screen.H/2 - 3, W: screen.W - 4})
		c.Error(a.failure)
		c.Gap(1)
		if c.Button("retry", ui.Rect{X: c.X, Y: c.Y, W: ui.ButtonWidth(m("core_retry")), H: 1}, m("core_retry"), ui.Primary) {
			a.open()
		}
	case waiting:
		c := a.Column(ui.Rect{X: 4, Y: screen.H/2 - 3, W: screen.W - 6})
		a.Spinner(c.X-2, c.Y)
		c.Heading(m("tui_in_use_heading"))
		c.Faint(m("tui_in_use_body"))
		c.Gap(1)
		if c.Flow().Button("quit", m("tui_quit"), ui.Plain) {
			a.Quit()
		}
	case locked:
		a.drawUnlock()
	case ready:
		a.combos()
		a.drawNavBar(ui.Rect{W: screen.W, H: 1})
		a.Column(ui.Rect{Y: 1, W: screen.W}).Line()
		top := 1 + max(a.noticeRows, 1) // a short notice covers just the line
		view := ui.Rect{Y: top, W: screen.W, H: screen.H - 1 - top}
		a.Within(view, func() { a.page.draw(view) })
		if a.menu != nil {
			a.menu.draw()
		}
	}
	for _, d := range slices.Clone(a.dialogs) {
		d.draw()
	}
	a.drawNotices(notices)
	a.keys()
	a.drawStatus(ui.Rect{Y: screen.H - 1, W: screen.W, H: 1})
}

func (a *App) drawStatus(r ui.Rect) {
	t := a.Theme
	a.Fill(r, t.Base200)
	x := r.W
	if a.phase == ready {
		mode := " " + m("tui_network_"+string(a.network.Mode)) + " "
		look := t.Success
		switch a.network.Mode {
		case network.Offline:
			look = t.Error
		case network.Download:
			look = t.Warning
		}
		x -= ui.Width(mode)
		place := ui.Rect{X: x, Y: r.Y, W: ui.Width(mode), H: 1}
		a.Print(x, r.Y, mode, ui.Style{Color: t.Readable(look, t.Base200), Bold: true})
		if a.Clicked(place) {
			a.openSettings("network")
		}
	}
	left := 1
	if tip := a.Tip(); tip != "" {
		left += a.Print(left, r.Y, ui.Truncate(ui.OneLine(tip), x-2), ui.Style{Color: t.BaseContent}) + 3
	}
	if space := (ui.Rect{X: left, Y: r.Y, W: x - left - 1, H: 1}); a.phase == ready && (a.menu != nil || len(a.dialogs) > 0 || a.InModal()) {
		a.drawDialogHints(space)
	} else if a.phase == ready {
		a.drawHints(space)
	}
}

// drawDialogHints shows the keys for what is above the page.
func (a *App) drawDialogHints(r ui.Rect) {
	hints := [][2]string{{"Tab", m("tui_key_next_area")}}
	if !a.InField() {
		hints = append(hints, [2]string{"Enter", m("tui_key_choose")})
	} else if a.Enters() {
		hints = append(hints, [2]string{"Enter", m("tui_network_continue")})
	}
	escape := m("user_profile_close")
	if a.EscapeStays() {
		escape = m("tui_key_normal_mode")
	}
	if len(a.dialogs) > 0 {
		if _, ok := a.dialogs[len(a.dialogs)-1].(*networkDialog); ok {
			escape = "" // it has to be answered
		}
	}
	if escape != "" {
		hints = append([][2]string{{"Esc", escape}}, hints...)
	}
	x := r.X
	if mode := a.Mode(); a.InField() && (mode == "normal" || mode == "visual") {
		x += a.Print(x, r.Y, m("tui_mode_"+mode), ui.Style{Color: a.Theme.Readable(a.Theme.Accent, a.Theme.Base200), Bold: true}) + 2
	}
	for _, hint := range hints {
		if x+ui.Width(hint[0])+1+ui.Width(hint[1]) > r.X+r.W {
			return
		}
		x += a.Print(x, r.Y, hint[0], ui.Style{Color: a.Theme.Readable(a.Theme.Primary, a.Theme.Base200), Bold: true}) + 1
		x += a.Print(x, r.Y, hint[1], ui.Style{Color: a.Theme.Readable(a.Theme.Faint(), a.Theme.Base200)}) + 2
	}
}

func (a *App) userName() string {
	switch {
	case a.account == nil:
		return ""
	case !a.account.Registered:
		return m("tui_guest")
	}
	return a.accountName()
}

func (a *App) accountName() string {
	if a.account.Profile != nil && a.account.Profile.Username != "" {
		return a.account.Profile.Username
	}
	key := a.account.Keyring.PublicKey
	return key[:min(6, len(key))] + "…" + key[max(len(key)-4, 0):]
}

func (a *App) drawNavBar(r ui.Rect) {
	defer a.Group("nav")()
	switch {
	case r.W < 100:
		a.StartGroup("nav", "nav/menu")
	case a.route().page == "chats":
		a.StartGroup("nav", "nav/chats")
	default:
		a.StartGroup("nav", "nav/characters")
	}
	section := func(page string) ui.Look {
		at := a.route().page
		if at == "character" || at == "new" || at == "edit" {
			at = "characters"
		}
		if at == page {
			return ui.Selected
		}
		return ui.Ghost
	}
	add, settings := m("navbar_new_character"), "⚙ "+m("navbar_account_settings")
	left, right := 0, r.W
	drawSettings := func(label string) {
		if a.Button("nav/settings", ui.Rect{X: r.W - ui.ButtonWidth(label), Y: r.Y, W: ui.ButtonWidth(label), H: 1}, label, ui.Ghost) {
			a.openSettings("")
		}
		a.Explain("nav/settings", m("tui_settings_tip"))
	}
	place := func(label string) ui.Rect {
		w := ui.ButtonWidth(label)
		left += w
		return ui.Rect{X: left - w, Y: r.Y, W: w, H: 1}
	}
	if r.W < 100 {
		items := []ui.Item{
			{Label: m("navbar_nav_characters"), Do: func() { a.visit(route{page: "characters"}) }},
			{Label: m("navbar_nav_chats"), Do: func() { a.visit(route{page: "chats"}) }},
			{Label: add, Do: func() { a.visit(route{page: "new"}) }},
			{Label: settings, Do: func() { a.openSettings("") }},
			{Label: m("tui_about"), Do: func() { a.visit(route{page: "about"}) }},
		}
		a.Menu("nav/menu", place("☰"), "☰", ui.Ghost, items)
		if r.W >= 60 {
			defer drawSettings(settings)
			right -= ui.ButtonWidth(settings)
		}
	} else {
		for _, link := range []struct{ page, label string }{{"characters", "1 " + m("navbar_nav_characters")}, {"chats", "2 " + m("navbar_nav_chats")}} {
			if a.Button("nav/"+link.page, place(link.label), link.label, section(link.page)) {
				a.visit(route{page: link.page})
			}
		}
		if name := ui.OneLine(a.userName()); name != "" {
			settings += " · " + ui.Truncate(name, 16)
		}
		defer drawSettings(settings)
		right -= ui.ButtonWidth(settings)
		right -= ui.ButtonWidth(add) + 1
		defer func(x int) {
			if a.Button("nav/new", ui.Rect{X: x, Y: r.Y, W: ui.ButtonWidth(add), H: 1}, add, ui.Primary) {
				a.visit(route{page: "new"})
			}
		}(right)
	}
	label := m("navbar_search_button")
	if a.browser.searching {
		label = "…"
	}
	button := ui.Rect{X: right - ui.ButtonWidth(label) - 1, Y: r.Y, W: ui.ButtonWidth(label), H: 1}
	_, submitted := a.Edit("nav/search", ui.Rect{X: left + 1, Y: r.Y, W: button.X - left - 2, H: 1}, &a.browser.query,
		ui.Field{Placeholder: m("tui_search_placeholder"), Submit: true, Brief: true})
	if a.Button("nav/go", button, label, ui.Primary) || submitted {
		a.submitSearch()
	}
}

func (a *App) submitSearch() {
	query := strings.TrimSpace(a.browser.query)
	if _, shared, ok := strings.Cut(query, "/shared?d="); ok {
		a.browser.query = a.browser.shown.query
		a.visit(route{page: "shared", id: shared})
		return
	}
	if id := share.CharacterID(query); id != "" {
		a.browser.query = a.browser.shown.query
		a.visit(route{page: "character", id: id})
		return
	}
	r := route{page: "characters", query: query, tags: strings.Join(a.browser.tags, ",")}
	if a.route() == r {
		a.browser.search()
	} else {
		a.visit(r)
	}
}

// noticeKind is how a notice looks.
type noticeKind int

const (
	noticeInfo noticeKind = iota
	noticeSuccess
	noticeWarning
	noticeError
)

const noticeTime = 7 * time.Second

type notice struct {
	text  string
	kind  noticeKind
	label string // of the action, if there is one
	do    func()
	stays bool // when the action is used, but not above dialogs
}

// notify shows a message until time is over, or until the user closes it if
// that's zero.
func (a *App) notify(text string, kind noticeKind, visible time.Duration) *notice {
	n := &notice{text: text, kind: kind}
	a.notices = append(a.notices, n)
	if visible > 0 {
		time.AfterFunc(visible, func() { a.Do(func() { a.dismiss(n) }) })
	}
	return n
}

func (a *App) dismiss(n *notice) {
	a.notices = slices.DeleteFunc(a.notices, func(other *notice) bool { return other == n })
}

func problem(err error) string { return m("error_generic", "message", err.Error()) }

// notifyError ignores what the user canceled.
func (a *App) notifyError(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		a.notify(problem(err), noticeError, noticeTime)
	}
}

// shownNotice is a notice with its text in lines.
type shownNotice struct {
	*notice
	at    int // in all notices
	lines []ui.Line
}

// color returns the colors of the text and the background.
func (n *notice) color(t *ui.Theme) (ui.Color, ui.Color) {
	switch n.kind {
	case noticeSuccess:
		return t.SuccessContent, t.Success
	case noticeWarning:
		return t.WarningContent, t.Warning
	case noticeError:
		return t.ErrorContent, t.Error
	}
	return t.InfoContent, t.Info
}

// shownNotices returns the notices there is space for, and their rows.
func (a *App) shownNotices() (out []shownNotice, rows int) {
	screen := a.Screen()
	for i, n := range a.notices {
		left := max(screen.H/3, 1) - rows
		if n.stays && len(a.dialogs) > 0 || left <= 0 { // it can wait
			continue
		}
		width := screen.W - 6
		if n.label != "" {
			width -= ui.ButtonWidth(n.label) + 1
		}
		color, _ := n.color(a.Theme)
		lines := ui.Wrap([]ui.Span{{Text: n.text, Style: ui.Style{Color: color}}}, width)
		lines = lines[:min(len(lines), left)]
		out, rows = append(out, shownNotice{n, i, lines}), rows+len(lines)
	}
	return out, rows
}

// drawNotices shows them in rows of their own: below the navigation bar, or
// below a dialog if there is one.
func (a *App) drawNotices(notices []shownNotice) {
	screen, y := a.Screen(), 1
	if a.noticeRows == 0 {
		y = screen.H - a.Below
	}
	for _, n := range notices {
		r := ui.Rect{Y: y, W: screen.W, H: len(n.lines)}
		y += r.H
		id := fmt.Sprintf("notice/%d", n.at)
		color, fill := n.color(a.Theme)
		a.Popup(r, false, func() {
			a.Fill(r, fill)
			for i, line := range n.lines {
				a.PrintLine(r.X+1, r.Y+i, line)
			}
			cross := ui.Rect{X: r.X + r.W - 3, Y: r.Y, W: 3, H: 1}
			if w := ui.ButtonWidth(n.label); n.label != "" && a.Button(id+"/do", ui.Rect{X: cross.X - w - 1, Y: r.Y, W: w, H: 1}, n.label, ui.Plain) {
				if !n.stays {
					a.dismiss(n.notice)
				}
				n.do()
				return
			}
			focused, closed := a.Pressable(id+"/close", cross)
			look := ui.Style{Color: color, Bold: true}
			if focused {
				a.Fill(cross, color)
				look.Color = fill
			}
			a.Print(cross.X+1, cross.Y, "✕", look)
			if closed || a.Clicked(r) {
				a.dismiss(n.notice)
			}
		})
	}
}

// generation is a reply being written.
type generation struct {
	cancel context.CancelFunc
	draft  bool // of the user's own message
}

func prompt(c *data.Character) ai.Character {
	return ai.Character{SystemPrompt: c.SystemPrompt, Personality: c.Personality, Scenario: c.Scenario, ExampleDialogues: c.ExampleDialogues}
}
