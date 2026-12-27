package api

import (
	"context"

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
		return f(ctx, c.social, in)
	})
}

func (c *Core) socialOperations() map[string]operation {
	return map[string]operation{
		"account.load": withStore(c, func(_ nothing) (data.Account, error) { return c.data.Identity() }),
		"account.register": withSocial(c, func(ctx context.Context, s *social.Client, in identity.ProfileFields) (data.Account, error) {
			return s.Register(ctx, in)
		}),
		"account.update": withSocial(c, func(ctx context.Context, s *social.Client, in identity.ProfileFields) (data.Account, error) {
			return s.UpdateProfile(ctx, in)
		}),
		"account.export": withStore(c, func(_ nothing) (string, error) { return c.data.ExportAccount() }),
		// Takes a backup file or a bare nsec.
		"account.import": withStore(c, func(in string) (data.Account, error) { return c.data.ImportAccount(in) }),
		"account.logOut": withStore(c, func(_ nothing) (data.Account, error) { return c.data.LogOut() }),
		// Runs until canceled, reporting social.ProfileUpdate.
		"account.follow": wrapCall(func(ctx context.Context, _ nothing, emit func([]byte)) (nothing, error) {
			if err := c.open(); err != nil {
				return nothing{}, err
			}
			return nothing{}, c.social.FollowProfile(ctx, func(update social.ProfileUpdate) {
				if out, err := jsonx.Marshal(update); err == nil {
					emit(out)
				}
			})
		}),
		// null if there is no profile.
		"profile.get": withSocial(c, func(ctx context.Context, s *social.Client, pubkey string) (*data.Profile, error) {
			return s.Profile(ctx, pubkey)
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
