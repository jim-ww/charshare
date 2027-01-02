package tui

import (
	"context"
	"errors"
	"os"
	"strings"

	"charshare/core/backup"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/social"
	"charshare/native"
	"charshare/tui/ui"
)

// eraseDialog lets the user delete all data, which takes more than a key.
type eraseDialog struct {
	app   *App
	typed string
}

func (a *App) askToErase() {
	a.Forget("erase")
	a.dialogs = append(a.dialogs, &eraseDialog{app: a})
}

func (d *eraseDialog) draw() {
	a := d.app
	if a.Modal("erase", 72, max(a.ScrollHeight("erase/scroll"), 14)+2, func(c *ui.Column) {
		c.Text(m("data_tab_erase_heading"), ui.Style{Color: a.Theme.Error, Bold: true})
		c.Gap(1)
		c.Label(m("data_tab_erase_body") + " " + m("data_tab_erase_ai") + " " + m("tui_erase_same_data"))
		c.Gap(1)
		c.Label(m("data_tab_erase_stays"))
		if a.registered() {
			flow := c.Flow()
			if flow.Button("erase/characters", m("tui_erase_characters"), ui.Plain) {
				a.close(d)
				a.menu = nil
				a.browser.filter = "published"
				a.visit(route{page: "characters"})
			}
			if flow.Button("erase/comments", m("tui_erase_comments"), ui.Plain) {
				a.close(d)
				a.openSettings("comments")
			}
			flow.End()
		}
		c.Gap(1)
		if a.registered() {
			c.Error(m("data_tab_erase_account", "name", ui.OneLine(a.accountName())))
			flow := c.Flow()
			if flow.Button("erase/backup", m("account_tab_backup_current"), ui.Primary) {
				a.exportData(backup.Account)
			}
			flow.End()
			c.Gap(1)
		}
		word := m("data_tab_erase_word")
		c.Label(m("data_tab_erase_type", "word", word))
		a.Home("erase/word")
		a.Edit("erase/word", c.Row(1), &d.typed, ui.Field{Brief: true})
		c.Gap(1)
		flow := c.Flow()
		if flow.Button("erase/no", m("confirm_dialog_cancel"), ui.Plain) {
			a.close(d)
		}
		if flow.Button("erase/yes", m("data_tab_erase_button"), enabled(ui.Danger, strings.EqualFold(strings.TrimSpace(d.typed), word))) {
			a.eraseEverything()
		}
		flow.End()
	}) {
		a.close(d)
	}
}

// eraseEverything deletes all data and goes on like at the first start.
func (a *App) eraseEverything() {
	a.phase = opening
	a.policy.Set(network.Settings{Mode: network.Offline})
	clear(a.unsaved)
	for _, g := range a.generating {
		g.cancel()
	}
	a.stop()
	a.stopWrites()
	stored(a, func() (left error, err error) {
		a.unfinished.Wait() // as they are saved when canceled
		if err := a.Vault.Erase(); err != nil {
			return nil, err
		}
		dir, err := native.ImageBackupDir()
		if err == nil {
			err = os.RemoveAll(dir)
		}
		left = errors.Join(err, a.keychain.Forget(), native.SetRemembering(false))
		if a.keychain.Off() {
			left = errors.Join(left, a.keychain.Use(true)) // which is the default
		}
		if a.platform.Engine != nil {
			left = errors.Join(left, a.platform.Engine.Erase())
		}
		return left, nil
	}, func(left, err error) {
		a.reset()
		a.keychainOff = a.keychain.Off()
		a.reload()
		switch {
		case err != nil:
			a.notify(m("data_tab_erase_failed", "message", err.Error()), noticeError, 0)
		case left != nil:
			a.notify(m("data_tab_erase_incomplete", "message", left.Error()), noticeWarning, 0)
		default:
			a.notify(m("tui_erase_done"), noticeSuccess, noticeTime)
		}
	})
}

// reset forgets everything that is about the user's data, also at the start.
func (a *App) reset() {
	a.ctx, a.stop = context.WithCancel(context.Background())
	a.writes, a.stopWrites = context.WithCancel(context.Background())
	a.history, a.at, a.page = []route{{}}, 0, nil
	a.menu, a.settingsTab, a.dialogs, a.notices, a.backupNotice, a.about = nil, "", nil, nil, nil, aboutPage{}
	a.preferences, a.account, a.profileSynced, a.stopProfile = data.DefaultPreferences(), nil, false, nil
	a.chatsReady, a.charactersReady = false, false
	a.groups = nil
	a.list, a.chatFailures = map[string]*data.ChatSummary{}, map[string]error{}
	a.chats, a.chatOrder, a.unsaved, a.streaming = map[string]*data.Chat{}, nil, map[string]map[string]any{}, map[string]string{}
	a.generating, a.chatErrors, a.expandedChats, a.bubbles = map[string]*generation{}, map[string]*aiProblem{}, map[string]bool{}, map[bubbleKey]*bubble{}
	a.setup, a.aiNeeded, a.aiNeed = newAISetup(a), false, aiNeed{}
	a.conversations = map[string]*conversation{}
	a.personas, a.own, a.saved = nil, nil, nil
	a.cache, a.loads, a.names = map[string]*data.Character{}, map[string]*characterLoad{}, map[string]string{}
	a.followed, a.followedFor, a.likes, a.counts = map[string]bool{}, "", map[string]social.Likes{}, map[*data.Character]characterTokens{}
	// Answers to earlier searches may still arrive.
	a.browser = browser{app: a, latest: a.browser.latest + 1, feed: a.browser.feed + 1, unnamed: map[string]bool{}}
	a.pictures.app, a.pictures.waiting = a, nil
	clear(a.pictures.byURL)
	a.imageBackup = imageBackup{app: a}
	lastFolder = ""
	a.Forget("")
}
