package social

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"charshare/core/data"
	"charshare/core/nostr"
)

const (
	commentKind      = 1111 // NIP-22
	maxCommentLength = 2000 // in UTF-16 units, as browsers count
)

var errCommentNotFound = errors.New("Comment not found.")

type Comment struct {
	ID          string `json:"id"`
	CharacterID string `json:"character_id"`
	Content     string `json:"content"`
	// ParentID is the comment that started the thread, or empty for that one
	// itself, even if this replies to another reply.
	ParentID  data.Ref   `json:"parent_id"`
	Author    string     `json:"author"` // public key
	CreatedAt data.Time  `json:"created_at"`
	UpdatedAt data.Time  `json:"updated_at"`
	Deleted   bool       `json:"deleted"` // the author has asked for it
	DeletedAt *data.Time `json:"deleted_at"`
	// Blocked is whether the user has blocked the author.
	Blocked bool `json:"blocked"`
}

// parseComment returns nil for comments on anything but characters. Uppercase
// tags are for what is commented on, and lowercase ones for what is directly
// replied to.
func parseComment(e nostr.Event) *Comment {
	root, _ := e.Value("A")
	character := characterFromAddress(root)
	if e.Kind != commentKind || character == "" {
		return nil
	}
	created := data.Time(e.CreatedAt) * 1000
	c := &Comment{ID: e.ID, CharacterID: character, Content: e.Content, Author: e.PubKey, CreatedAt: created, UpdatedAt: created}
	// The e tag of a comment that isn't a reply is a version of the
	// character.
	kind, hasKind := e.Value("k")
	if parent, _ := e.Value("e"); !hasKind || kind == strconv.Itoa(commentKind) {
		c.ParentID = data.Ref(parent)
	}
	return c
}

// threadRelays returns where comments on an author's characters are: the
// user's relays and those where the author publishes or looks for mentions
// (NIP-65).
func (c *Client) threadRelays(ctx context.Context, author string) ([]string, error) {
	relays, err := c.authorRelays(ctx, author)
	if err != nil {
		return nil, err
	}
	return addPublicRelays(relays, c.relayList(ctx, author, relays).Read), nil
}

// Comments returns all comments on a character, oldest first.
func (c *Client) Comments(ctx context.Context, characterID string) ([]*Comment, error) {
	author, _ := data.SplitCharacterID(characterID)
	address := characterAddress(characterID)
	if address == "" {
		return []*Comment{}, nil
	}
	relays, err := c.threadRelays(ctx, author)
	if err != nil {
		return nil, err
	}
	// Some small relays can't search for uppercase tags. The lowercase one
	// finds at least the comments that aren't replies.
	filters := []nostr.Filter{
		{Kinds: []uint16{commentKind}, Tags: map[string][]string{"A": {address}}},
		{Kinds: []uint16{commentKind}, Tags: map[string][]string{"a": {address}}},
	}
	comments := []*Comment{}
	seen := map[string]bool{}
	err = c.queryAll(ctx, relays, filters, func(e nostr.Event) {
		if comment := parseComment(e); comment != nil && comment.CharacterID == characterID && !seen[e.ID] {
			seen[e.ID] = true
			comments = append(comments, comment)
		}
	})
	if err != nil {
		return nil, err
	}
	if err := c.markBlocked(comments); err != nil {
		return nil, err
	}
	flattenThreads(comments)
	slices.SortFunc(comments, func(a, b *Comment) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return comments, c.markDeleted(ctx, relays, comments)
}

// flattenThreads makes all replies in a thread belong to its first comment.
// Replies to missing comments start their own.
func flattenThreads(comments []*Comment) {
	parents := map[string]string{}
	for _, comment := range comments {
		parents[comment.ID] = string(comment.ParentID)
	}
	for _, comment := range comments {
		root := comment.ID
		// IDs are hashes of the parent's ID, so there can't be a loop.
		for parents[root] != "" {
			parent := parents[root]
			if _, ok := parents[parent]; !ok {
				break
			}
			root = parent
		}
		comment.ParentID = ""
		if root != comment.ID {
			comment.ParentID = data.Ref(root)
		}
	}
}

func (c *Client) markBlocked(comments []*Comment) error {
	preferences, err := c.Data.Preferences()
	if err != nil {
		return err
	}
	user, err := c.Data.Identity()
	if err != nil {
		return err
	}
	for _, comment := range comments {
		comment.Blocked = AuthorBlocked(comment.Author, preferences, user.Keyring.PublicKey)
	}
	return nil
}

// markDeleted marks comments whose author has asked relays to delete them
// (NIP-09).
func (c *Client) markDeleted(ctx context.Context, relays []string, comments []*Comment) error {
	deleted, err := c.Data.DeletedComments()
	if err != nil {
		return err
	}
	byID := map[string]*Comment{}
	var ids []string
	for _, comment := range comments {
		byID[comment.ID] = comment
		ids = append(ids, comment.ID)
		if at, ok := deleted[comment.ID]; ok {
			comment.Deleted, comment.DeletedAt = true, &at
		}
	}
	for batch := range slices.Chunk(ids, 100) {
		// The comments are still useful if this fails.
		c.Pool.Query(ctx, relays, nostr.Filter{Kinds: []uint16{deletionKind}, Tags: map[string][]string{"e": batch}}, func(e nostr.Event) {
			for _, tag := range e.Tags {
				if len(tag) < 2 || tag[0] != "e" {
					continue
				}
				if comment := byID[tag[1]]; comment != nil && !comment.Deleted && comment.Author == e.PubKey {
					at := data.Time(e.CreatedAt) * 1000
					comment.Deleted, comment.DeletedAt = true, &at
				}
			}
		})
	}
	return nil
}

// OwnComments returns the user's comments on all characters, newest first.
func (c *Client) OwnComments(ctx context.Context) ([]*Comment, error) {
	account, err := c.Data.Account()
	if errors.Is(err, data.ErrNoAccount) {
		return []*Comment{}, nil
	}
	if err != nil {
		return nil, err
	}
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return nil, err
	}
	comments := []*Comment{}
	_, err = c.Pool.Query(ctx, relays, nostr.Filter{Kinds: []uint16{commentKind}, Authors: []string{account.PublicKey}}, func(e nostr.Event) {
		if comment := parseComment(e); comment != nil {
			comments = append(comments, comment)
		}
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(comments, func(a, b *Comment) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return comments, c.markDeleted(ctx, relays, comments)
}

func (c *Client) commentEvent(ctx context.Context, relays []string, id string) (*nostr.Event, error) {
	event, _, err := c.latest(ctx, relays, nostr.Filter{IDs: []string{id}, Kinds: []uint16{commentKind}})
	if err == nil && event == nil {
		err = errCommentNotFound
	}
	return event, err
}

// relayHint returns where others can find what someone published, or "".
func (c *Client) relayHint(ctx context.Context, author string) string {
	relays, err := c.configuredRelays()
	if err != nil {
		return ""
	}
	for _, address := range c.relayList(ctx, author, relays).Write {
		if isPublicRelay(address) {
			return address
		}
	}
	return ""
}

// PostComment comments on a character, or on another comment if replyTo isn't
// empty.
func (c *Client) PostComment(ctx context.Context, characterID, replyTo, content string) error {
	account, err := c.Data.Account()
	if err != nil {
		return err
	}
	if strings.TrimSpace(content) == "" {
		return errors.New("The comment is empty.")
	}
	if len(utf16.Encode([]rune(content))) > maxCommentLength {
		return fmt.Errorf("Comment exceeds the %d character limit.", maxCommentLength)
	}
	author, _ := data.SplitCharacterID(characterID)
	event, err := c.characterEvent(ctx, characterID)
	if err != nil {
		return err
	}
	if event == nil {
		return data.ErrCharacterNotFound
	}
	if character := parseCharacter(*event); character == nil || !character.CommentsEnabled {
		return errors.New("The author has turned off comments.")
	}
	relays, err := c.threadRelays(ctx, author)
	if err != nil {
		return err
	}
	address, kind, hint := event.Address(), strconv.Itoa(characterKind), c.relayHint(ctx, author)
	tags := []nostr.Tag{{"A", address, hint}, {"K", kind}, {"P", author, hint}}
	if replyTo == "" {
		tags = append(tags, nostr.Tag{"a", address, hint}, nostr.Tag{"e", event.ID, hint, author}, nostr.Tag{"k", kind}, nostr.Tag{"p", author, hint})
	} else {
		parent, err := c.commentEvent(ctx, relays, replyTo)
		if err != nil {
			return err
		}
		if comment := parseComment(*parent); comment == nil || comment.CharacterID != characterID {
			return errCommentNotFound
		}
		if parent.PubKey == account.PublicKey {
			return errors.New("Can't reply to your own comment.")
		}
		hint := c.relayHint(ctx, parent.PubKey)
		tags = append(tags, nostr.Tag{"e", parent.ID, hint, parent.PubKey}, nostr.Tag{"k", strconv.Itoa(commentKind)}, nostr.Tag{"p", parent.PubKey, hint})
		relays = append(relays, c.relayList(ctx, parent.PubKey, relays).Read...)
	}
	_, err = c.publish(ctx, account, nostr.Template{Kind: commentKind, Tags: tags, Content: content}, nil, relays...)
	return err
}

// DeleteComment asks relays to delete one of the user's comments, which not
// all may do.
func (c *Client) DeleteComment(ctx context.Context, id string) error {
	account, err := c.Data.Account()
	if err != nil {
		return err
	}
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return err
	}
	event, err := c.commentEvent(ctx, relays, id)
	if err != nil {
		return err
	}
	if event.PubKey != account.PublicKey {
		return errors.New("Only the author can delete this comment.")
	}
	var extra []string // where it was published too
	if comment := parseComment(*event); comment != nil {
		author, _ := data.SplitCharacterID(comment.CharacterID)
		if extra, err = c.threadRelays(ctx, author); err != nil {
			return err
		}
	}
	if err := c.requestDeletion(ctx, account, commentKind, 0, []nostr.Tag{{"e", id}}, extra...); err != nil {
		return err
	}
	return c.Data.SaveDeletedComment(id)
}
