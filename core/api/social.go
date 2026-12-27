package api

import (
	"context"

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
