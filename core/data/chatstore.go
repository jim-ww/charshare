package data

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"charshare/core/jsonx"
	"charshare/core/store"
	"charshare/core/vault"
)

// Every chat has a document, its head, with the settings and the newest
// messages. Once these get too large, the older ones move to a new part. Parts
// never change: a new version gets another key, and the head says which ones
// belong to the chat. So whoever knows the head knows whether anything has
// changed, and most changes only write the head.
//
//	charshare:chat-<hash of the ID>          head
//	charshare:chat-<hash of the ID>-<random> part

const (
	chatPrefix = store.Prefix + "chat-"
	// OldChatsKey held all chats in one document. Older versions of the app,
	// also in another browser tab, still write it.
	OldChatsKey = store.Prefix + "chats"

	// Bytes of messages in a head before some move to a part, and those that
	// stay.
	maxHead  = 32 << 10
	keptHead = 8 << 10
	maxPart  = maxHead - keptHead

	// openChats is how many chats are kept decoded.
	openChats = 4
	// maxAttempts is for changes in several browser tabs at once.
	maxAttempts = 5
)

var errMissingPart = errors.New("some of its messages are missing")

func headKey(id string) string {
	hash := sha256.Sum256([]byte(id))
	return chatPrefix + hex.EncodeToString(hash[:16])
}

func isHeadKey(key string) bool {
	hash, ok := strings.CutPrefix(key, chatPrefix)
	return ok && len(hash) == 32 && !strings.Contains(hash, "-")
}

func isChatKey(key string) bool { return strings.HasPrefix(key, chatPrefix) }

// ChatSummary is a chat without its messages.
type ChatSummary struct {
	ID          string   `json:"id"`
	CreatedAt   Time     `json:"created_at"`
	Backgrounds []string `json:"backgrounds"`
	ChatFields
	// Messages counts all, and Shown those of the shown conversation.
	Messages     int  `json:"message_count"`
	Shown        int  `json:"shown_count"`
	LastActivity Time `json:"last_activity"`
}

func (s *ChatSummary) clone() *ChatSummary {
	out := *s
	out.Backgrounds, out.TTSProvider = slices.Clone(s.Backgrounds), cloneTTS(s.TTSProvider)
	return &out
}

func cloneTTS(p *TTSProvider) *TTSProvider {
	if p == nil {
		return nil
	}
	return new(*p)
}

// Summary returns the chat without its messages.
func (c *Chat) Summary() *ChatSummary {
	return (&ChatSummary{
		ID: c.ID, CreatedAt: c.CreatedAt, Backgrounds: c.Backgrounds, ChatFields: c.ChatFields,
		Messages: len(c.Messages), Shown: len(c.ActivePath()), LastActivity: c.LastActivity(),
	}).clone()
}

func (c *Chat) clone() *Chat {
	out := *c
	out.Messages, out.ActiveChild = slices.Clone(c.Messages), maps.Clone(c.ActiveChild)
	out.Backgrounds, out.TTSProvider = slices.Clone(c.Backgrounds), cloneTTS(c.TTSProvider)
	return &out
}

// chatHead is the start of the document, which is all that a list of chats
// needs. The messages come last.
type chatHead struct {
	ID    string  `json:"id"`
	Order float64 `json:"order"` // in which chats were added
	// Damaged is a chat that couldn't be read, as it was found. There is
	// nothing else then.
	Damaged jsontext.Value `json:"damaged,omitzero"`
	Counts  chatCounts     `json:"counts"`
	Parts   []string       `json:"parts"` // the random ends of their keys
	Chat    jsontext.Value `json:"chat,omitzero"`
}

type chatCounts struct {
	Messages     int  `json:"messages"`
	Shown        int  `json:"shown"`
	LastActivity Time `json:"last_activity"`
}

// chatPart is some of the messages, with the entries of ActiveChild for them.
type chatPart struct {
	Messages []Message         `json:"messages"`
	Active   map[string]string `json:"active"`
}

type rawPart struct {
	Messages []jsontext.Value  `json:"messages"`
	Active   map[string]string `json:"active"`
}

type rawHead struct {
	chatHead
	rawPart
}

// chatInfo is what a list needs. It's shared, so it must not be changed.
type chatInfo struct {
	id      string
	order   float64
	summary *ChatSummary // nil if damaged
}

// openChat is a chat with where its messages are. It's shared, so it must not
// be changed.
type openChat struct {
	info  *chatInfo
	chat  *Chat
	parts []partRange
}

type partRange struct {
	name string
	size int // messages in it, which follow those of the part before
}

// doc is a document that is stored, or going to be at the end of a Batch.
type doc struct {
	value  any
	json   []byte
	stored *vault.Document // nil if it's only in the batch
}

func (d *doc) plain() ([]byte, error) {
	if d.stored != nil {
		return d.stored.Plain()
	}
	return d.json, nil
}

// batch collects the changes of Data.Batch.
type batch struct {
	lists  map[string]*batched // documents that are lists of items
	change vault.Change
	gone   map[string]bool
}

type batched struct {
	items   collection
	changed bool
}

func newBatch() *batch {
	return &batch{
		lists: map[string]*batched{}, gone: map[string]bool{},
		change: vault.Change{Put: map[string]vault.Content{}, Expect: map[string]*vault.Document{}},
	}
}

func (b *batch) list(key string) *batched {
	if b == nil {
		return nil
	}
	return b.lists[key]
}

func (b *batch) add(change vault.Change) {
	for key, document := range change.Expect {
		_, put := b.change.Put[key]
		if _, known := b.change.Expect[key]; !known && !put && !b.gone[key] {
			b.change.Expect[key] = document
		}
	}
	for _, key := range change.Delete {
		delete(b.change.Put, key)
		b.gone[key] = true
	}
	for key, content := range change.Put {
		delete(b.gone, key)
		b.change.Put[key] = content
	}
}

// documents returns nil for missing ones.
func (d *Data) documents(keys ...string) ([]*doc, error) {
	out := make([]*doc, len(keys))
	stored, at := []string{}, []int{}
	for i, key := range keys {
		if d.batch != nil {
			if content, ok := d.batch.change.Put[key]; ok {
				out[i] = &doc{value: content.Value, json: content.JSON}
				continue
			}
			if d.batch.gone[key] {
				continue
			}
		}
		stored, at = append(stored, key), append(at, i)
	}
	if len(stored) == 0 {
		return out, nil
	}
	found, err := d.vault.Documents(stored...)
	if err != nil {
		return nil, err
	}
	for i, document := range found {
		if document != nil {
			out[at[i]] = &doc{value: document.Value, stored: document}
		}
	}
	return out, nil
}

func (d *Data) document(key string) (*doc, error) {
	found, err := d.documents(key)
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

func (d *Data) chatKeys() ([]string, error) {
	keys, err := d.vault.Keys()
	if err != nil {
		return nil, err
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return !isChatKey(key) || d.batch != nil && d.batch.gone[key] })
	if d.batch != nil {
		for key := range d.batch.change.Put {
			if isChatKey(key) {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
	}
	return keys, nil
}

func (d *Data) apply(change vault.Change) error {
	if d.batch != nil {
		d.batch.add(change)
		return nil
	}
	if err := d.vault.Apply(change); err != nil {
		return err
	}
	for key, content := range change.Put {
		if _, ok := content.Value.(*openChat); ok {
			d.keepOpen(key)
		}
	}
	return nil
}

// keepOpen forgets the messages of the chat that hasn't been used for longest.
func (d *Data) keepOpen(key string) {
	d.openMu.Lock()
	defer d.openMu.Unlock()
	d.open = append([]string{key}, slices.DeleteFunc(d.open, func(other string) bool { return other == key })...)
	for len(d.open) > openChats {
		d.vault.Replace(d.open[len(d.open)-1], func(value any) any {
			if opened, ok := value.(*openChat); ok {
				return opened.info
			}
			return value
		})
		d.open = d.open[:len(d.open)-1]
	}
}

// nextOrder puts new chats last.
func (d *Data) nextOrder() float64 {
	d.lastOrder = max(d.lastOrder+1, float64(time.Now().UnixMilli()))
	return d.lastOrder
}

// decodeInfo reads a head until it has all but the messages.
func decodeInfo(document []byte) (*chatInfo, *chatHead, error) {
	decoder := jsontext.NewDecoder(bytes.NewBuffer(document), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if start, err := decoder.ReadToken(); err != nil || start.Kind() != '{' {
		return nil, nil, errors.Join(errors.New("not a chat"), err)
	}
	var head chatHead
	fields := map[string]any{
		"id": &head.ID, "order": &head.Order, "damaged": &head.Damaged, "counts": &head.Counts, "parts": &head.Parts, "chat": &head.Chat,
	}
	for missing := len(fields) - 1; missing > 0 && decoder.PeekKind() != '}'; { // either damaged or chat
		token, err := decoder.ReadToken()
		if err != nil {
			return nil, nil, err
		}
		name := token.String()
		if field := fields[name]; field != nil {
			delete(fields, name)
			missing--
			err = json.UnmarshalDecode(decoder, field)
		} else {
			err = decoder.SkipValue()
		}
		if err != nil {
			return nil, nil, err
		}
	}
	info := &chatInfo{id: head.ID, order: head.Order}
	if head.Damaged != nil {
		if chat, err := decodeChat(head.Damaged); err == nil {
			info.summary = chat.Summary() // this version can read it
		}
		return info, &head, nil
	}
	chat, err := decodeChat(head.Chat)
	if err != nil {
		return info, &head, nil
	}
	info.summary = chat.Summary()
	info.summary.Messages, info.summary.Shown, info.summary.LastActivity = head.Counts.Messages, head.Counts.Shown, head.Counts.LastActivity
	return info, &head, nil
}

// list returns all chats in the order they were added.
func (d *Data) list() ([]*chatInfo, error) {
	keys, err := d.chatKeys()
	if err != nil {
		return nil, err
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return !isHeadKey(key) })
	heads, err := d.documents(keys...)
	if err != nil {
		return nil, err
	}
	infos, _ := parallel(heads, func(head *doc) (*chatInfo, error) {
		if head == nil {
			return nil, nil // deleted by another browser tab
		}
		switch value := head.value.(type) {
		case *chatInfo:
			return value, nil
		case *openChat:
			return value.info, nil
		}
		plain, err := head.plain()
		if err != nil {
			return &chatInfo{id: "?"}, nil // one that's damaged can't hide the others
		}
		info, _, err := decodeInfo(plain)
		if err != nil {
			return &chatInfo{id: "?"}, nil
		}
		if head.stored != nil {
			head.stored.Remember(info)
		}
		return info, nil
	})
	infos = slices.DeleteFunc(infos, func(info *chatInfo) bool { return info == nil })
	slices.SortStableFunc(infos, func(a, b *chatInfo) int {
		if a.order != b.order {
			return int(min(max(a.order-b.order, -1), 1))
		}
		return strings.Compare(a.id, b.id)
	})
	return infos, nil
}

func parallel[In, Out any](in []In, f func(In) (Out, error)) ([]Out, error) {
	out, failures := make([]Out, len(in)), make([]error, len(in))
	workers := min(runtime.GOMAXPROCS(0), len(in))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(in); i += workers {
				out[i], failures[i] = f(in[i])
			}
		})
	}
	wg.Wait()
	return out, errors.Join(failures...)
}

// openStored returns a chat and the head it's from. The chat is nil if it
// can't be read, and the head is nil if there is none.
func (d *Data) openStored(id string, keep bool) (*openChat, *doc, error) {
	key := headKey(id)
	for attempt := 1; ; attempt++ {
		head, err := d.document(key)
		if err != nil {
			return nil, nil, err
		}
		if head == nil {
			return nil, nil, ErrChatNotFound
		}
		if opened, ok := head.value.(*openChat); ok {
			if keep && head.stored != nil {
				d.keepOpen(key)
			}
			return opened, head, nil
		}
		opened, err := d.decodeOpen(key, head)
		// Another browser tab may have replaced a part after the head was read.
		if errors.Is(err, errMissingPart) && attempt < maxAttempts {
			continue
		}
		if errors.As(err, new(unreadable)) {
			return nil, head, fmt.Errorf("this chat can't be read: %w", err)
		}
		if err != nil {
			return nil, nil, err
		}
		if keep && head.stored != nil {
			head.stored.Remember(opened)
			d.keepOpen(key)
		}
		return opened, head, nil
	}
}

// unreadable is an error in a document, as opposed to one in reading it.
type unreadable struct{ error }

func (e unreadable) Unwrap() error { return e.error }

func (d *Data) decodeOpen(key string, document *doc) (*openChat, error) {
	plain, err := document.plain()
	if err != nil {
		return nil, unreadable{err}
	}
	info, head, err := decodeInfo(plain)
	if err != nil {
		return nil, unreadable{err}
	}
	if head.Damaged != nil {
		chat, err := decodeChat(head.Damaged)
		if err != nil {
			return nil, unreadable{errors.Unwrap(err)}
		}
		return &openChat{info: info, chat: chat}, nil
	}
	chat, err := decodeChat(head.Chat)
	if err != nil {
		return nil, unreadable{errors.Unwrap(err)}
	}
	keys := make([]string, len(head.Parts))
	for i, name := range head.Parts {
		keys[i] = key + "-" + name
	}
	documents, err := d.documents(keys...)
	if err != nil {
		return nil, err
	}
	if slices.Contains(documents, nil) {
		return nil, unreadable{errMissingPart}
	}
	parts, err := parallel(append(documents, document), func(part *doc) (*chatPart, error) {
		json := plain
		if part != document {
			var err error
			if json, err = part.plain(); err != nil {
				return nil, err
			}
		}
		out := new(chatPart)
		return out, jsonx.Unmarshal(json, out)
	})
	if err != nil {
		return nil, unreadable{err}
	}
	opened := &openChat{info: info, chat: chat}
	total, active := 0, 0
	for _, part := range parts {
		total, active = total+len(part.Messages), active+len(part.Active)
	}
	chat.Messages, chat.ActiveChild = make([]Message, 0, total), make(map[string]string, active)
	for i, part := range parts {
		chat.Messages = append(chat.Messages, part.Messages...)
		maps.Copy(chat.ActiveChild, part.Active)
		if i < len(head.Parts) {
			opened.parts = append(opened.parts, partRange{head.Parts[i], len(part.Messages)})
		}
	}
	return opened, nil
}

func sameMessage(a, b *Message) bool {
	return a.ID == b.ID && a.ParentID == b.ParentID && a.Role == b.Role && a.CreatedAt == b.CreatedAt && a.UpdatedAt == b.UpdatedAt &&
		a.Content == b.Content && bytes.Equal(a.Unknown, b.Unknown)
}

// put adds to change what is needed to save a chat. before is the saved
// version, or nil. raw has the messages if they are to be kept exactly as they
// are, or else is nil.
func (before *openChat) put(change *vault.Change, id string, order float64, chat *Chat, fields jsontext.Value, raw []jsontext.Value) error {
	key := headKey(id)
	encode := func(i int) (jsontext.Value, error) {
		if raw != nil {
			return raw[i], nil
		}
		return jsonx.Marshal(&chat.Messages[i])
	}
	var parts []partRange
	inParts := 0 // entries of ActiveChild
	addPart := func(messages []jsontext.Value, from int) error {
		part := rawPart{messages, map[string]string{}}
		for _, message := range chat.Messages[from : from+len(messages)] {
			if child, ok := chat.ActiveChild[message.ID]; ok {
				part.Active[message.ID] = child
			}
		}
		json, err := jsonx.Marshal(part)
		if err != nil {
			return err
		}
		name := strings.ReplaceAll(uuid.NewV4().String(), "-", "")
		change.Put[key+"-"+name] = vault.Content{JSON: json}
		parts = append(parts, partRange{name, len(messages)})
		inParts += len(part.Active)
		return nil
	}

	at := 0 // the first message that isn't in a part yet
	if before != nil {
		old := before.chat.Messages
		for _, part := range before.parts {
			from, children, changed := at, 0, false
			for i := range old[:part.size] {
				if at == len(chat.Messages) || chat.Messages[at].ID != old[i].ID {
					changed = true // removed
					continue
				}
				child, ok := chat.ActiveChild[old[i].ID]
				oldChild, oldOK := before.chat.ActiveChild[old[i].ID]
				changed = changed || child != oldChild || ok != oldOK || !sameMessage(&chat.Messages[at], &old[i])
				at++
				if ok {
					children++
				}
			}
			old = old[part.size:]
			if !changed {
				parts = append(parts, part)
				inParts += children
				continue
			}
			change.Delete = append(change.Delete, key+"-"+part.name)
			if at == from {
				continue
			}
			messages := make([]jsontext.Value, 0, at-from)
			for i := from; i < at; i++ {
				message, err := encode(i)
				if err != nil {
					return err
				}
				messages = append(messages, message)
			}
			if err := addPart(messages, from); err != nil {
				return err
			}
		}
	}

	rest, size := make([]jsontext.Value, 0, len(chat.Messages)-at), 0
	for i := at; i < len(chat.Messages); i++ {
		message, err := encode(i)
		if err != nil {
			return err
		}
		rest, size = append(rest, message), size+len(message)
	}
	if size > maxHead {
		for size > keptHead && len(rest) > 1 {
			n, partSize := 0, 0
			for n < len(rest)-1 && size > keptHead && (n == 0 || partSize+len(rest[n]) <= maxPart) {
				partSize, size = partSize+len(rest[n]), size-len(rest[n])
				n++
			}
			if err := addPart(rest[:n], at); err != nil {
				return err
			}
			rest, at = rest[n:], at+n
		}
	}

	active := map[string]string{}
	for _, message := range chat.Messages[at:] {
		if child, ok := chat.ActiveChild[message.ID]; ok {
			active[message.ID] = child
		}
	}
	// Looking for entries that belong to no message takes longest.
	if inParts+len(active) != len(chat.ActiveChild) {
		saved := make(map[string]bool, at)
		for _, message := range chat.Messages[:at] {
			saved[message.ID] = true
		}
		for parent, child := range chat.ActiveChild {
			if !saved[parent] {
				active[parent] = child
			}
		}
	}
	if fields == nil {
		settings := *chat
		settings.Messages, settings.ActiveChild = nil, nil
		var err error
		if fields, err = jsonx.Marshal(&settings); err != nil {
			return err
		}
	}
	info := &chatInfo{id: id, order: order, summary: chat.Summary()}
	names := make([]string, len(parts))
	for i, part := range parts {
		names[i] = part.name
	}
	json, err := jsonx.Marshal(rawHead{
		chatHead{
			ID: id, Order: order, Parts: names, Chat: fields,
			Counts: chatCounts{info.summary.Messages, info.summary.Shown, info.summary.LastActivity},
		},
		rawPart{rest, active},
	})
	if err != nil {
		return err
	}
	change.Put[key] = vault.Content{JSON: json, Value: &openChat{info, chat.clone(), parts}}
	return nil
}

func newChange() vault.Change {
	return vault.Change{Put: map[string]vault.Content{}, Expect: map[string]*vault.Document{}}
}

// expect makes the change fail if the document isn't what it was read as.
func expect(change *vault.Change, key string, document *doc) {
	switch {
	case document == nil:
		change.Expect[key] = nil
	case document.stored != nil:
		change.Expect[key] = document.stored
	}
}

// saveChat needs the head that before is from. Both are nil for a new chat.
func (d *Data) saveChat(id string, before *openChat, head *doc, chat *Chat) error {
	order := d.nextOrder()
	if before != nil {
		order = before.info.order
	} else if head != nil {
		if plain, err := head.plain(); err == nil {
			if info, _, err := decodeInfo(plain); err == nil {
				order = info.order
			}
		}
	}
	change := newChange()
	if err := before.put(&change, id, order, chat, nil, nil); err != nil {
		return err
	}
	if before == nil && head != nil { // it can't be read
		parts, err := d.partKeys(id)
		if err != nil {
			return err
		}
		change.Delete = append(change.Delete, parts...)
	}
	expect(&change, headKey(id), head)
	return d.apply(change)
}

// partKeys also returns ones that no head refers to.
func (d *Data) partKeys(id string) ([]string, error) {
	keys, err := d.chatKeys()
	prefix := headKey(id) + "-"
	return slices.DeleteFunc(keys, func(key string) bool { return !strings.HasPrefix(key, prefix) }), err
}

// retrying calls f again if another browser tab has made its change obsolete.
func retrying(f func() error) error {
	for attempt := 1; ; attempt++ {
		if err := f(); !errors.Is(err, store.ErrChanged) || attempt == maxAttempts {
			return err
		}
	}
}

func (d *Data) deleteChat(id string) error {
	head, err := d.document(headKey(id))
	if err != nil || head == nil {
		return err
	}
	change := newChange()
	if change.Delete, err = d.partKeys(id); err != nil {
		return err
	}
	change.Delete = append(change.Delete, headKey(id))
	expect(&change, headKey(id), head)
	return d.apply(change)
}

// deleteChats repeats it for what another browser tab adds meanwhile.
func (d *Data) deleteChats() error {
	for range maxAttempts {
		keys, err := d.chatKeys()
		if err != nil {
			return err
		}
		old, err := d.document(OldChatsKey)
		if err != nil {
			return err
		}
		if old != nil {
			keys = append(keys, OldChatsKey)
		}
		if len(keys) == 0 {
			return nil
		}
		change := newChange()
		change.Delete = keys
		if err := d.apply(change); err != nil {
			return err
		}
	}
	return store.ErrChanged
}

// adoptOldChats takes over what is in the document of older versions, if there
// is one. It's called before everything that has to do with chats, as such a
// version may be running in another browser tab.
func (d *Data) adoptOldChats() error {
	old, err := d.document(OldChatsKey)
	if err != nil || old == nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.adoptOldChatsLocked()
}

func (d *Data) adoptOldChatsLocked() error {
	return retrying(func() error {
		old, err := d.document(OldChatsKey)
		if err != nil || old == nil {
			return err
		}
		plain, err := old.plain()
		if err != nil {
			return fmt.Errorf("%s: %w", OldChatsKey, err)
		}
		var items collection
		if err := jsonx.Unmarshal(plain, &items); err != nil {
			return fmt.Errorf("%s: %w", OldChatsKey, err)
		}
		change := newChange()
		change.Delete = []string{OldChatsKey}
		expect(&change, OldChatsKey, old)
		for id, raw := range items.All() {
			if err := d.adopt(&change, id, raw); err != nil {
				return err
			}
		}
		return d.apply(change)
	})
}

// adopt never drops messages. If it can't tell which of two versions of a chat
// is newer, it keeps both.
func (d *Data) adopt(change *vault.Change, id string, raw jsontext.Value) error {
	chat, invalid := decodeChat(raw)
	before, head, err := d.openStored(id, false)
	switch {
	case errors.Is(err, ErrChatNotFound):
		return d.putRaw(change, id, raw, chat)
	case head == nil:
		return err
	case before != nil && invalid == nil:
		if before.chat.hasAllOf(chat) {
			return nil
		}
		if chat.hasAllOf(before.chat) {
			expect(change, headKey(id), head)
			return before.put(change, id, before.info.order, chat, nil, nil)
		}
	case before == nil:
		plain, err := head.plain()
		if err != nil {
			return err
		}
		if _, saved, err := decodeInfo(plain); err == nil && sameJSON(saved.Damaged, raw) {
			return nil
		}
	}
	id = uuid.NewV4().String()
	if invalid == nil {
		chat.ID = id
		if raw, err = jsonx.Marshal(chat); err != nil {
			return err
		}
	}
	return d.putRaw(change, id, raw, chat)
}

func (c *Chat) hasAllOf(other *Chat) bool {
	contents := make(map[string]string, len(c.Messages))
	for _, message := range c.Messages {
		contents[message.ID] = message.Content
	}
	return !slices.ContainsFunc(other.Messages, func(message Message) bool {
		content, ok := contents[message.ID]
		return !ok || content != message.Content
	})
}

// putRaw adds a new chat without changing anything in it. chat is nil if it
// can't be read.
func (d *Data) putRaw(change *vault.Change, id string, raw jsontext.Value, chat *Chat) error {
	key, order := headKey(id), d.nextOrder()
	change.Expect[key] = nil
	if chat == nil {
		json, err := jsonx.Marshal(chatHead{ID: id, Order: order, Damaged: raw})
		change.Put[key] = vault.Content{JSON: json}
		return err
	}
	var fields object
	var messages []jsontext.Value
	if err := jsonx.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if list, ok := fields.Get("messages"); ok {
		if err := jsonx.Unmarshal(list, &messages); err != nil {
			return err
		}
	}
	fields.Delete("messages")
	fields.Delete("active_child")
	settings, err := jsonx.Marshal(fields)
	if err != nil {
		return err
	}
	if raw.Kind() == 'n' { // it has no defaults then
		settings = raw
	}
	if err := (*openChat)(nil).put(change, id, order, chat, settings, messages); err != nil {
		return err
	}
	content := change.Put[key]
	content.Value = content.Value.(*openChat).info // there may be many
	change.Put[key] = content
	return nil
}
