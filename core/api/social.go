package api

import (
	"context"

	"charshare/core/backup"
	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/social"
)

// withSocial is like withStore, for operations that wait for relays.
func withSocial[In, Out any](c *Core, f func(context.Context, *social.Client, In) (Out, error)) operation {
	return wrapCall(func(ctx context.Context, in In, _ func([]byte)) (Out, error) {
		if err := c.open(); err != nil {
			var none Out
			return none, err
		}
		return f(ctx, c.Social, in)
	})
}

// streamSocial is for operations that also report progress.
func streamSocial[In, Event, Out any](c *Core, f func(context.Context, *social.Client, In, func(Event)) (Out, error)) operation {
	return wrapCall(func(ctx context.Context, in In, emit func([]byte)) (Out, error) {
		if err := c.open(); err != nil {
			var none Out
			return none, err
		}
		return f(ctx, c.Social, in, func(event Event) {
			if out, err := jsonx.Marshal(event); err == nil {
				emit(out)
			}
		})
	})
}

type saveCharacterInput struct {
	Character social.CharacterDraft `json:"character"`
	LocalOnly bool                  `json:"localOnly"`
}

type deleteCharacterInput struct {
	ID          string `json:"id"`
	RemoveLocal bool   `json:"removeLocal"`
}

type keepPublishedInput struct {
	ID   string `json:"id"`
	Keep bool   `json:"keep"`
}

type saveCopyInput struct {
	Character *data.Character `json:"character"`
	Auto      bool            `json:"auto"`
}

type postCommentInput struct {
	CharacterID string   `json:"characterId"`
	ReplyTo     data.Ref `json:"replyTo"`
	Content     string   `json:"content"`
}

type importBackupInput struct {
	backup.File
	Only    []backup.Category `json:"only"` // null for all
	Replace []backup.Item     `json:"replace"`
}

type browseInput struct {
	OldestFirst bool `json:"oldestFirst"`
}

type searchInput struct {
	Query string   `json:"query"`
	Tags  []string `json:"tags"`
}

// ownCharacter leaves out what the UI doesn't need.
type ownCharacter struct {
	ID            string          `json:"id"`
	Published     bool            `json:"published"`
	KeepPublished bool            `json:"keepPublished"`
	Character     *data.Character `json:"character"`
}

func showOwn(own *data.OwnCharacter, err error) (*ownCharacter, error) {
	if own == nil || err != nil {
		return nil, err
	}
	return &ownCharacter{own.ID, own.Published, own.KeepPublished != nil && *own.KeepPublished, own.Character}, nil
}

func (c *Core) characterOperations() map[string]operation {
	return map[string]operation{
		// Those without a character are published ones that weren't found yet.
		"characters.list": withStore(c, func(_ nothing) ([]*ownCharacter, error) {
			all, err := c.Data.OwnCharacters()
			if err != nil {
				return nil, err
			}
			out := []*ownCharacter{}
			for _, own := range all {
				shown, _ := showOwn(own, nil)
				out = append(out, shown)
			}
			return out, nil
		}),
		// Reports each character that changed.
		"characters.sync": streamSocial(c, func(ctx context.Context, s *social.Client, _ nothing, emit func(*ownCharacter)) (nothing, error) {
			return nothing{}, s.SyncCharacters(ctx, func(own *data.OwnCharacter) {
				shown, _ := showOwn(own, nil)
				emit(shown)
			})
		}),
		"characters.save": withSocial(c, func(ctx context.Context, s *social.Client, in saveCharacterInput) (*ownCharacter, error) {
			return showOwn(s.SaveCharacter(ctx, in.Character, in.LocalOnly))
		}),
		"characters.publish": withSocial(c, func(ctx context.Context, s *social.Client, id string) (*ownCharacter, error) {
			return showOwn(s.PublishCharacter(ctx, id))
		}),
		// null once nothing is left here.
		"characters.delete": withSocial(c, func(ctx context.Context, s *social.Client, in deleteCharacterInput) (*ownCharacter, error) {
			return showOwn(s.DeleteCharacter(ctx, in.ID, in.RemoveLocal))
		}),
		"characters.restore": withSocial(c, func(ctx context.Context, s *social.Client, id string) (*ownCharacter, error) {
			return showOwn(s.RestoreCharacter(ctx, id))
		}),
		"characters.fork": withSocial(c, func(_ context.Context, s *social.Client, source *data.Character) (*ownCharacter, error) {
			return showOwn(s.ForkCharacter(source))
		}),
		"characters.keepPublished": withSocial(c, func(_ context.Context, s *social.Client, in keepPublishedInput) (*ownCharacter, error) {
			return showOwn(s.KeepPublished(in.ID, in.Keep))
		}),
		// What relays have, or null.
		"characters.get": withSocial(c, func(ctx context.Context, s *social.Client, id string) (*data.Character, error) {
			return s.Character(ctx, id)
		}),
		// Runs until canceled, reporting social.CharacterUpdate.
		"characters.follow": streamSocial(c, func(ctx context.Context, s *social.Client, id string, emit func(social.CharacterUpdate)) (nothing, error) {
			return nothing{}, s.FollowCharacter(ctx, id, emit)
		}),

		"saved.list": withStore(c, func(_ nothing) ([]*data.SavedCharacter, error) { return c.Data.SavedCharacters() }),
		"saved.save": withStore(c, func(in saveCopyInput) (*data.SavedCharacter, error) {
			return c.Data.SaveCharacter(in.Character, in.Auto)
		}),
		"saved.remove": withStore(c, func(id string) (nothing, error) { return nothing{}, c.Data.RemoveSavedCharacter(id) }),

		"comments.list": withSocial(c, func(ctx context.Context, s *social.Client, characterID string) ([]*social.Comment, error) {
			return s.Comments(ctx, characterID)
		}),
		// The user's, on all characters.
		"comments.own": withSocial(c, func(ctx context.Context, s *social.Client, _ nothing) ([]*social.Comment, error) {
			return s.OwnComments(ctx)
		}),
		"comments.post": withSocial(c, func(ctx context.Context, s *social.Client, in postCommentInput) (nothing, error) {
			return nothing{}, s.PostComment(ctx, in.CharacterID, string(in.ReplyTo), in.Content)
		}),
		"comments.delete": withSocial(c, func(ctx context.Context, s *social.Client, id string) (nothing, error) {
			return nothing{}, s.DeleteComment(ctx, id)
		}),
		"likes.get": withSocial(c, func(ctx context.Context, s *social.Client, target social.LikeTarget) (social.Likes, error) {
			return s.Likes(ctx, target)
		}),
		"likes.toggle": withSocial(c, func(ctx context.Context, s *social.Client, target social.LikeTarget) (social.Likes, error) {
			return s.ToggleLike(ctx, target)
		}),

		"backup.export": withStore(c, func(categories []backup.Category) (backup.File, error) {
			return c.Backup.Export(categories)
		}),
		"backup.inspect": wrap(backup.Inspect),
		"backup.import": withSocial(c, func(ctx context.Context, _ *social.Client, in importBackupInput) ([]backup.Summary, error) {
			return c.Backup.Import(ctx, in.File, in.Only, in.Replace)
		}),

		// Returns the first page, reporting its characters as they arrive.
		"browse.start": streamSocial(c, func(ctx context.Context, s *social.Client, in browseInput, emit func(*data.Character)) (social.Page, error) {
			return s.Browse(ctx, in.OldestFirst, emit)
		}),
		"browse.more": withSocial(c, func(ctx context.Context, s *social.Client, _ nothing) (social.Page, error) {
			return s.BrowseMore(ctx)
		}),
		"browse.search": withSocial(c, func(ctx context.Context, s *social.Client, in searchInput) ([]*data.Character, error) {
			return s.Search(ctx, in.Query, in.Tags)
		}),
	}
}

func (c *Core) socialOperations() map[string]operation {
	return map[string]operation{
		"account.load": withStore(c, func(_ nothing) (data.Account, error) { return c.Data.Identity() }),
		"account.register": withSocial(c, func(ctx context.Context, s *social.Client, in identity.ProfileFields) (data.Account, error) {
			return s.Register(ctx, in)
		}),
		"account.update": withSocial(c, func(ctx context.Context, s *social.Client, in identity.ProfileFields) (data.Account, error) {
			return s.UpdateProfile(ctx, in)
		}),
		// Takes a backup file or a bare nsec.
		"account.import": withStore(c, func(in string) (data.Account, error) { return c.Data.ImportAccount(in) }),
		"account.logOut": withStore(c, func(_ nothing) (data.Account, error) { return c.Data.LogOut() }),
		// Runs until canceled, reporting social.ProfileUpdate.
		"account.follow": streamSocial(c, func(ctx context.Context, s *social.Client, _ nothing, emit func(social.ProfileUpdate)) (nothing, error) {
			return nothing{}, s.FollowProfile(ctx, emit)
		}),
		// null if there is no profile.
		"profile.get": withSocial(c, func(ctx context.Context, s *social.Client, pubkey string) (*data.Profile, error) {
			return s.Profile(ctx, pubkey)
		}),
		// The public key for a username or public key, or "".
		"profile.find": withSocial(c, func(ctx context.Context, s *social.Client, author string) (string, error) {
			return s.FindAuthor(ctx, author)
		}),
		// The usernames for public keys, as far as they are known.
		"profile.names": withSocial(c, func(ctx context.Context, s *social.Client, pubkeys []string) (map[string]string, error) {
			return s.Usernames(ctx, pubkeys)
		}),
		"relays.list": withSocial(c, func(ctx context.Context, s *social.Client, _ nothing) ([]string, error) {
			return s.OwnRelays(ctx)
		}),
		"relays.publish": withSocial(c, func(ctx context.Context, s *social.Client, addresses []string) (nothing, error) {
			return nothing{}, s.PublishRelays(ctx, addresses)
		}),
		// Each returns the public keys the user follows.
		"contacts.list": withSocial(c, func(ctx context.Context, s *social.Client, _ nothing) ([]string, error) {
			return s.Following(ctx)
		}),
		"contacts.follow": withSocial(c, func(ctx context.Context, s *social.Client, pubkey string) ([]string, error) {
			return s.Follow(ctx, pubkey)
		}),
		"contacts.unfollow": withSocial(c, func(ctx context.Context, s *social.Client, pubkey string) ([]string, error) {
			return s.Unfollow(ctx, pubkey)
		}),
	}
}
