package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/tui/ui"
)

// localOllama is where Ollama is unless the user has changed it.
const localOllama = "http://localhost:11434"

// aiSetup guides people to an AI that writes the replies. What it does goes on
// while the dialog is closed. The one of the web app is the same, see
// AiSetupDialog.svelte.
type aiSetup struct {
	app     *App
	open    bool
	steps   []setupStep // the last one is shown
	engine  ai.EngineStatus
	target  data.ProviderConfig // where models are downloaded to and run
	models  []modelChoice
	model   int // chosen
	address string
	key     string
	agreed  bool

	job      *setupJob
	failure  string
	details  string
	detailed bool // they are shown
	blocked  bool // by the network settings
}

type setupStep int

const (
	setupWhere   setupStep = iota // on this device or online
	setupHave                     // whether there is an Ollama
	setupAddress                  // of Ollama
	setupInstall                  // Ollama
	setupModel
	setupOnline
	setupDone
)

type jobKind int

const (
	otherJob jobKind = iota
	engineJob
	modelJob
)

// setupJob is what is being done right now.
type setupJob struct {
	kind     jobKind
	progress ai.Progress
	cancel   context.CancelFunc
}

type modelChoice struct {
	name  string
	size  int64  // of the download, or 0 if it's there already
	label string // or "" if it isn't a recommended one
}

func newAISetup(a *App) *aiSetup { return &aiSetup{app: a, steps: []setupStep{setupWhere}} }

func (a *App) openAISetup() {
	d := a.setup
	if d.open {
		return
	}
	if d.job == nil && d.step() == setupWhere {
		configs := a.preferences.ProviderConfigs
		if c, ok := configs.Get(string(data.Ollama)); ok {
			d.address = c.BaseURL
		}
		if c, ok := configs.Get(string(data.OpenRouter)); ok {
			d.key, d.agreed = c.APIKey, c.TOSAgreed
		}
		a.Forget("aisetup/")
	}
	d.open = true
	a.dialogs = append(a.dialogs, d)
	a.FocusHome()
}

func (d *aiSetup) close() {
	d.open = false
	d.app.close(d)
	if d.job == nil {
		d.steps = []setupStep{setupWhere}
		d.fail(nil)
	}
}

func (d *aiSetup) step() setupStep { return d.steps[len(d.steps)-1] }

func (d *aiSetup) show(step setupStep) {
	d.fail(nil)
	d.steps = append(slices.Clip(d.steps), step)
	if d.open {
		d.app.FocusHome()
	}
}

func (d *aiSetup) back() {
	d.fail(nil)
	d.steps = d.steps[:len(d.steps)-1]
	d.app.FocusHome()
}

func (d *aiSetup) downloading() bool { return d.job != nil && d.job.kind != otherJob }

// fail shows an error of what was tried last, or none for nil.
func (d *aiSetup) fail(err error) {
	d.failure, d.details, d.blocked, d.detailed = "", "", false, false
	if err == nil {
		return
	}
	if d.blocked = network.IsBlocked(err); d.blocked {
		d.failure = m("tui_ai_setup_blocked", "mode", m("tui_network_"+string(d.app.network.Mode)))
		return
	}
	d.failure, d.details = m("ai_setup_failed"), err.Error()
}

// setupWork does one thing at a time in the background.
func setupWork[T any](d *aiSetup, kind jobKind, work func(context.Context, func(ai.Progress)) (T, error), done func(T, error)) {
	if d.job != nil {
		return
	}
	a := d.app
	d.fail(nil)
	ctx, cancel := context.WithCancel(a.ctx)
	job := &setupJob{kind: kind, cancel: cancel}
	d.job = job
	go func() {
		var last time.Time
		out, err := work(ctx, func(p ai.Progress) {
			if p.Done >= p.Total || time.Since(last) > 200*time.Millisecond {
				last = time.Now()
				a.Do(func() { job.progress = p })
			}
		})
		a.Do(func() {
			stopped := ctx.Err() != nil
			cancel()
			if d.job != job {
				return
			}
			d.job = nil
			if a.setup != d { // everything was erased
				return
			}
			if !stopped {
				done(out, err)
			}
			if d.open {
				a.FocusHome()
			}
		})
	}()
}

// announce tells the user about something that has finished while the dialog
// was closed.
func (d *aiSetup) announce(text string, kind noticeKind, label string) {
	if !d.open {
		n := d.app.notify(text, kind, 0)
		n.label, n.do = label, d.app.openAISetup
	}
}

type foundEngine struct {
	status    ai.EngineStatus
	installed []string
}

// findEngine starts it if it's there, and lists its models.
func (a *App) findEngine(ctx context.Context, target data.ProviderConfig) (out foundEngine, err error) {
	engine := a.platform.Engine
	if engine == nil {
		out.status.State = ai.EngineUnsupported
		return out, nil
	}
	if out.status, err = engine.Status(ctx); err != nil {
		return out, err
	}
	switch out.status.State {
	case ai.EngineStopped:
		if err := engine.Start(ctx); err != nil {
			return out, err
		}
	case ai.EngineMissing, ai.EngineUnsupported:
		return out, nil
	}
	out.installed, err = a.AI.Models(ctx, target)
	return out, err
}

// useEngine goes on with what was found.
func (d *aiSetup) useEngine(found foundEngine) {
	d.engine = found.status
	if state := found.status.State; state == ai.EngineMissing || state == ai.EngineUnsupported {
		if d.step() != setupInstall {
			d.show(setupInstall)
		}
		return
	}
	if d.step() == setupInstall { // there's nothing to go back to
		d.back()
	}
	d.showModels(found.installed)
}

func (d *aiSetup) ollama(address string) data.ProviderConfig {
	return data.ProviderConfig{Provider: data.Ollama, BaseURL: strings.TrimSpace(address)}
}

// setUpLocally is for people who don't have Ollama, or don't know.
func (d *aiSetup) setUpLocally() {
	target := d.ollama(localOllama)
	setupWork(d, otherJob, func(ctx context.Context, _ func(ai.Progress)) (foundEngine, error) {
		return d.app.findEngine(ctx, target)
	}, func(found foundEngine, err error) {
		if err != nil {
			d.fail(err)
			return
		}
		d.target = target
		d.useEngine(found)
	})
}

func (d *aiSetup) install() {
	target := d.target
	setupWork(d, engineJob, func(ctx context.Context, emit func(ai.Progress)) (foundEngine, error) {
		if err := d.app.platform.Engine.Install(ctx, emit); err != nil {
			return foundEngine{}, err
		}
		return d.app.findEngine(ctx, target)
	}, func(found foundEngine, err error) {
		if err != nil {
			d.fail(err)
			d.announce(d.failure, noticeError, m("ai_setup_show"))
			return
		}
		d.useEngine(found)
		d.announce(m("ai_setup_engine_ready"), noticeSuccess, m("ai_setup_continue"))
	})
}

// connect is for people who have Ollama running somewhere.
func (d *aiSetup) connect() {
	target := d.ollama(d.address)
	setupWork(d, otherJob, func(ctx context.Context, _ func(ai.Progress)) ([]string, error) {
		return d.app.AI.Models(ctx, target)
	}, func(installed []string, err error) {
		if err != nil {
			d.explain(target, err)
			return
		}
		d.target = target
		d.showModels(installed)
	})
}

// explain shows an error like chats do.
func (d *aiSetup) explain(c data.ProviderConfig, err error) {
	failure := d.app.aiProblemWith(c, err)
	d.fail(err)
	d.failure, d.details, d.blocked = failure.here, failure.details, failure.blocked
}

func (d *aiSetup) showModels(installed []string) {
	index := func(name string) int {
		return slices.IndexFunc(installed, func(other string) bool { return strings.EqualFold(name, other) })
	}
	d.models = nil
	rest := slices.Clone(installed)
	for i, model := range ai.Recommended(data.Ollama, false) {
		choice := modelChoice{model.Name, model.Size, m("ai_setup_model_best")}
		if i > 0 {
			choice.label = m("ai_setup_model_small")
		}
		if index(model.Name) >= 0 {
			choice.size = 0
			rest = slices.DeleteFunc(rest, func(other string) bool { return strings.EqualFold(model.Name, other) })
		}
		d.models = append(d.models, choice)
	}
	for _, name := range rest {
		d.models = append(d.models, modelChoice{name: name})
	}
	d.model = max(slices.IndexFunc(d.models, func(c modelChoice) bool { return c.size == 0 && !strings.Contains(strings.ToLower(c.name), "embed") }), 0)
	d.show(setupModel)
}

// choose downloads the chosen model if it isn't there, and uses it from then
// on.
func (d *aiSetup) choose() {
	model, target := d.models[d.model], d.target
	target.Model = model.name
	if model.size == 0 {
		d.use(target)
		return
	}
	setupWork(d, modelJob, func(ctx context.Context, emit func(ai.Progress)) (struct{}, error) {
		return struct{}{}, d.app.AI.Download(ctx, target, emit)
	}, func(_ struct{}, err error) {
		if err != nil {
			d.fail(err)
			d.announce(d.failure, noticeError, m("ai_setup_show"))
			return
		}
		d.use(target)
		d.announce(m("ai_setup_done"), noticeSuccess, m("ai_setup_show"))
	})
}

func (d *aiSetup) connectOnline() {
	c := data.ProviderConfig{Provider: data.OpenRouter}
	if saved, ok := d.app.preferences.ProviderConfigs.Get(string(data.OpenRouter)); ok {
		c = *saved
	}
	c.APIKey, c.TOSAgreed = strings.TrimSpace(d.key), true
	setupWork(d, otherJob, func(ctx context.Context, _ func(ai.Progress)) (struct{}, error) {
		return struct{}{}, d.app.AI.Check(ctx, c)
	}, func(_ struct{}, err error) {
		if err != nil {
			d.explain(c, err)
			return
		}
		d.use(c)
	})
}

// use saves the choice.
func (d *aiSetup) use(c data.ProviderConfig) {
	a := d.app
	fields := map[string]any{"model": c.Model, "baseUrl": c.BaseURL}
	if c.Provider == data.OpenRouter {
		fields = map[string]any{"apiKey": c.APIKey, "tosAgreed": true}
	}
	a.preferenceEdits++
	stored(a, func() (*data.Preferences, error) {
		if _, err := a.Data.SwitchProvider(c.Provider); err != nil {
			return nil, err
		}
		if _, err := a.Data.UpdateProvider(patch(fields)); err != nil {
			return nil, err
		}
		return a.Data.UpdatePreferences(patch(map[string]any{"aiConfigured": true}))
	}, func(p *data.Preferences, err error) {
		a.preferenceEdits--
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			return
		}
		a.showPreferences(p)
		a.aiNeeded = false
		a.Forget("settings/ai/")
	})
	d.show(setupDone)
}

func (d *aiSetup) draw() {
	a := d.app
	if a.Modal("aisetup", 72, max(a.ScrollHeight("aisetup/scroll"), 12)+2, func(c *ui.Column) {
		title := m("ai_setup_title")
		if d.step() == setupDone {
			title = m("ai_setup_done")
		}
		c.Heading(title)
		c.Gap(1)
		if d.downloading() {
			d.drawProgress(c)
			c.Faint(m("ai_setup_background"))
		} else {
			d.drawStep(c)
			d.drawFailure(c)
		}
		c.Gap(1)
		flow := c.Flow()
		switch {
		case d.downloading():
			if flow.Button("aisetup/stop", m("ai_setup_stop"), ui.Plain) {
				d.job.cancel()
			}
			a.Home("aisetup/close")
			if flow.Button("aisetup/close", m("user_profile_close"), ui.Plain) {
				d.close()
			}
		case d.step() == setupDone:
			a.Home("aisetup/close")
			if flow.Button("aisetup/close", m("ai_setup_finish"), ui.Primary) {
				d.close()
			}
		default:
			if len(d.steps) > 1 && flow.Button("aisetup/back", m("ai_setup_back"), enabled(ui.Plain, d.job == nil)) {
				d.back()
			}
			if flow.Button("aisetup/close", m("ai_setup_later"), ui.Plain) {
				d.close()
			}
		}
		flow.End()
	}) {
		d.close()
	}
}

// option is a button with an explanation.
func (d *aiSetup) option(c *ui.Column, id, label, hint string, look ui.Look, recommended bool) bool {
	flow := c.Flow()
	pressed := flow.Button("aisetup/"+id, label, enabled(look, d.job == nil))
	if recommended {
		flow.Badge(m("ai_setup_recommended"), d.app.Theme.BaseContent, d.app.Theme.Base300)
	}
	flow.End()
	inside := &ui.Column{UI: c.UI, X: c.X + 1, Y: c.Y, W: c.W - 1}
	inside.Faint(hint)
	c.Y = inside.Y + 1
	return pressed
}

func (d *aiSetup) button(c *ui.Column, id, label string, look ui.Look) bool {
	flow := c.Flow()
	pressed := flow.Button("aisetup/"+id, label, look)
	flow.End()
	return pressed
}

func (d *aiSetup) drawStep(c *ui.Column) {
	a, idle := d.app, d.job == nil
	connect := m("ai_setup_connect")
	if !idle {
		connect = m("ai_setup_connecting")
	}
	switch d.step() {
	case setupWhere:
		c.Label(m("ai_setup_where"))
		c.Gap(1)
		a.Home("aisetup/local")
		if d.option(c, "local", m("ai_setup_local"), m("ai_setup_local_hint"), ui.Primary, true) {
			d.show(setupHave)
		}
		if d.option(c, "online", m("ai_setup_online"), m("ai_setup_online_hint"), ui.Plain, false) {
			d.show(setupOnline)
		}
	case setupHave:
		c.Label(m("ai_setup_have"))
		c.Faint(m("ai_setup_have_hint"))
		c.Gap(1)
		a.Home("aisetup/no")
		if d.option(c, "no", m("ai_setup_have_no"), m("ai_setup_have_no_hint"), ui.Primary, false) {
			d.setUpLocally()
		}
		if d.option(c, "yes", m("ai_setup_have_yes"), m("ai_setup_have_yes_hint"), ui.Plain, false) {
			d.show(setupAddress)
		}
	case setupAddress:
		c.Label(m("ai_setup_address"))
		a.Home("aisetup/address")
		_, entered := a.Edit("aisetup/address", c.Row(1), &d.address, ui.Field{Submit: true})
		c.Faint(m("ai_tab_ollama_hint"))
		c.Gap(1)
		ready := idle && strings.TrimSpace(d.address) != ""
		if d.button(c, "connect", connect, enabled(ui.Primary, ready)) || entered && ready {
			d.connect()
		}
	case setupInstall:
		if d.engine.State == ai.EngineMissing {
			c.Label(m("ai_setup_install"))
			c.Gap(1)
			a.Home("aisetup/install")
			if d.button(c, "install", m("ai_setup_download", "size", formatSize(d.engine.Size)), enabled(ui.Primary, idle)) {
				d.install()
			}
			return
		}
		c.Label(m("ai_setup_unsupported"))
		c.Gap(1)
		flow := c.Flow()
		a.Home("aisetup/again")
		if flow.Button("aisetup/site", "ollama.com/download", ui.Plain) {
			a.openURL("https://ollama.com/download")
		}
		if flow.Button("aisetup/again", m("ai_setup_check_again"), enabled(ui.Primary, idle)) {
			d.setUpLocally()
		}
		flow.End()
	case setupModel:
		d.drawModels(c)
	case setupOnline:
		c.Label(m("ai_setup_openrouter"))
		if d.button(c, "keys", m("ai_setup_openrouter_open"), ui.Plain) {
			a.openURL("https://openrouter.ai/keys")
		}
		c.Gap(1)
		c.Label(m("ai_setup_key"))
		a.Home("aisetup/key")
		_, entered := a.Edit("aisetup/key", c.Row(1), &d.key, ui.Field{Password: true, Submit: true})
		c.Faint(m("ai_tab_stored_locally"))
		c.Gap(1)
		c.Checkbox("aisetup/terms", m("ai_setup_terms"), &d.agreed)
		if d.button(c, "read", m("ai_setup_terms_open"), ui.Plain) {
			a.openURL(termsOf[data.OpenRouter])
		}
		c.Gap(1)
		ready := idle && d.agreed && strings.TrimSpace(d.key) != ""
		flow := c.Flow()
		if flow.Button("aisetup/connect", connect, enabled(ui.Primary, ready)) || entered && ready {
			d.connectOnline()
		}
		if flow.Button("aisetup/other", m("ai_setup_other"), enabled(ui.Plain, idle)) {
			d.close()
			a.openSettings("ai")
		}
		flow.End()
	case setupDone:
		c.Label(m("ai_setup_done_hint"))
	}
}

func (d *aiSetup) drawModels(c *ui.Column) {
	question := "ai_setup_model"
	if slices.ContainsFunc(d.models, func(c modelChoice) bool { return c.size == 0 }) {
		question = "ai_setup_model_choose"
	}
	c.Label(m(question))
	c.Faint(m("ai_setup_model_hint"))
	c.Gap(1)
	for i, model := range d.models {
		label, size := shortModelName(model.name), m("ai_setup_model_installed")
		if model.label != "" {
			label = model.label + " (" + label + ")"
		}
		if model.size > 0 {
			size = formatSize(model.size)
		}
		if c.Radio(fmt.Sprintf("aisetup/model/%d", i), label+" · "+size, i == d.model) {
			d.model = i
		}
	}
	c.Gap(1)
	label := m("ai_setup_model_use")
	if chosen := d.models[d.model]; chosen.size > 0 {
		label = m("ai_setup_download", "size", formatSize(chosen.size))
	}
	d.app.Home("aisetup/choose")
	if d.button(c, "choose", label, enabled(ui.Primary, d.job == nil)) {
		d.choose()
	}
}

func (d *aiSetup) drawFailure(c *ui.Column) {
	if d.failure == "" {
		return
	}
	a := d.app
	c.Gap(1)
	c.Error(d.failure)
	flow := c.Flow()
	if d.blocked && flow.Button("aisetup/network", m("tui_network_settings"), ui.Plain) {
		d.close()
		a.openSettings("network")
	}
	if d.details != "" && flow.Button("aisetup/details", m("ai_error_details"), ui.Plain) {
		d.detailed = !d.detailed
	}
	flow.End()
	if d.detailed {
		c.Faint(ui.Truncate(ui.OneLine(d.details), 400))
	}
}

// progressRows is how many drawProgress takes.
const progressRows = 3

func (d *aiSetup) drawProgress(c *ui.Column) {
	t, p := c.Theme, d.job.progress
	label := m("ai_setup_getting_model")
	if d.job.kind == engineJob {
		label = m("ai_setup_getting_engine")
	}
	c.Heading(ui.Truncate(label, c.W))
	bar := c.Row(1)
	c.Fill(bar, t.Base300)
	text := m("ai_setup_starting")
	if p.Total > 0 {
		bar.W = int(float64(bar.W) * float64(p.Done) / float64(p.Total))
		c.Fill(bar, t.Primary)
		text = m("ai_setup_progress", "done", formatSize(p.Done), "total", formatSize(p.Total)) + fmt.Sprintf(" · %d%%", p.Done*100/p.Total)
		if p.Done >= p.Total {
			text = m("ai_setup_preparing") // which isn't measured
		}
	}
	c.Faint(ui.Truncate(text, c.W))
}

// setupNotice is for chats while there is no AI.
type setupNotice struct{ setup *aiSetup }

func (n setupNotice) height(t *ui.Theme, width int) int {
	if n.setup.downloading() {
		return progressRows + 1
	}
	return ui.Rows(m("ai_setup_card"), width) + 1
}

func (n setupNotice) draw(a *App, c *ui.Column) {
	label, look := m("ai_setup_button"), ui.Primary
	if n.setup.downloading() {
		n.setup.drawProgress(c)
		label, look = m("ai_setup_show"), ui.Plain
	} else {
		c.Label(m("ai_setup_card"))
	}
	flow := c.Flow()
	if flow.Button("chat/setup", label, look) {
		a.openAISetup()
	}
	flow.End()
}

// aiNeed is what the answer to whether there is an AI depends on.
type aiNeed struct {
	aiTarget
	agreed, worked bool
}

func (a *App) currentNeed() aiNeed {
	return aiNeed{a.aiTarget(), a.preferences.Provider.TOSAgreed, a.preferences.AIConfigured}
}

// checkAI finds out whether the user has yet to choose an AI, but not while
// they are changing the settings.
func (a *App) checkAI() {
	need := a.currentNeed()
	if need == a.aiNeed || a.menu != nil || len(a.dialogs) > 0 || a.preferenceEdits > 0 {
		return
	}
	a.askNeed(need)
}

func (a *App) askNeed(need aiNeed) {
	a.aiNeed = need
	type answer struct{ needed, worked bool }
	fetched(a, func(ctx context.Context) (out answer, err error) {
		if out.needed, err = a.AI.NeedsSetup(ctx); err != nil {
			return out, err
		}
		p, err := a.Data.Preferences()
		if err == nil {
			out.worked = p.AIConfigured // noted by the core if it found one
		}
		return out, err
	}, func(out answer, err error) {
		if need != a.aiNeed || err != nil {
			return
		}
		if a.aiNeeded = out.needed; out.worked && !out.needed {
			a.aiWorked()
		}
	})
}

// aiWorked is for when the core has noted that the AI works.
func (a *App) aiWorked() {
	if !a.preferences.AIConfigured {
		next := *a.preferences
		next.AIConfigured = true
		a.preferences, a.aiNeeded = &next, false
	}
}

// eraseEngine deletes what was downloaded to run AI on this device.
func (a *App) eraseEngine() {
	stored(a, func() (*data.Preferences, error) {
		err := a.platform.Engine.Erase()
		p, readErr := a.Data.Preferences()
		if err == nil && readErr == nil && p.Provider.Provider == data.Ollama {
			p, readErr = a.Data.UpdatePreferences(patch(map[string]any{"aiConfigured": false}))
		}
		return p, errors.Join(err, readErr)
	}, func(p *data.Preferences, err error) {
		if p != nil {
			a.showPreferences(p)
			a.aiNeed = aiNeed{}
		}
		if err != nil {
			a.notifyError(err)
		}
		if a.menu != nil {
			a.menu.load()
		}
	})
}

// formatSize shows sizes as shops and app stores do.
func formatSize(bytes int64) string {
	if bytes >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(bytes)/1e6)
}

var (
	modelHost = regexp.MustCompile(`^(hf\.co|huggingface\.co)/[^/]+/`)
	modelTag  = regexp.MustCompile(`(?i)(-GGUF)?(:(latest|Q\d\w*))?$`)
)

// shortModelName is the part of a model's name that tells people something.
func shortModelName(name string) string {
	return ui.OneLine(modelTag.ReplaceAllString(modelHost.ReplaceAllString(name, ""), ""))
}
