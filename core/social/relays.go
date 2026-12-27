package social

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"charshare/core/nostr"
)

// RelayList is where someone publishes and expects to be mentioned (NIP-65).
type RelayList struct {
	Read  []string `json:"read"`
	Write []string `json:"write"`
}

func parseRelayList(e nostr.Event) RelayList {
	var list RelayList
	for _, tag := range e.Tags {
		address, read, write := parseRelayTag(tag)
		if read && !slices.Contains(list.Read, address) {
			list.Read = append(list.Read, address)
		}
		if write && !slices.Contains(list.Write, address) {
			list.Write = append(list.Write, address)
		}
	}
	return list
}

func parseRelayTag(tag nostr.Tag) (address string, read, write bool) {
	if len(tag) < 2 || tag[0] != "r" {
		return "", false, false
	}
	address, err := nostr.NormalizeURL(tag[1])
	if err != nil {
		return "", false, false
	}
	marker := ""
	if len(tag) > 2 {
		marker = tag[2]
	}
	return address, marker != "write", marker != "read"
}

func (c *Client) relayList(ctx context.Context, pubkey string, configured []string) RelayList {
	c.mu.Lock()
	list, ok := c.relayLists[pubkey]
	c.mu.Unlock()
	if ok {
		return list
	}
	event, missing, err := c.latest(ctx, configured, nostr.Filter{Kinds: []uint16{relayListKind}, Authors: []string{pubkey}})
	if event != nil {
		list = parseRelayList(*event)
	}
	if err == nil && (event != nil || len(missing) == 0) {
		c.rememberRelayList(pubkey, list)
	}
	return list
}

func (c *Client) rememberRelayList(pubkey string, list RelayList) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.relayLists[pubkey] = list
}

// authorRelays returns where to find what someone published: the user's
// relays and those the author writes to.
func (c *Client) authorRelays(ctx context.Context, pubkey string) ([]string, error) {
	relays, err := c.configuredRelays()
	if err != nil {
		return nil, err
	}
	return addPublicRelays(relays, c.relayList(ctx, pubkey, relays).Write), nil
}

func addPublicRelays(relays, more []string) []string {
	relays = slices.Clone(relays)
	added := 0
	for _, address := range more {
		if added < maxAuthorRelays && isPublicRelay(address) && !slices.Contains(relays, address) {
			relays = append(relays, address)
			added++
		}
	}
	return relays
}

// isPublicRelay keeps other people from making the app connect to devices in
// the user's home network.
func isPublicRelay(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "wss" {
		return false
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".local") &&
		!strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".internal")
}

// OwnRelays returns all relays in the user's published list.
func (c *Client) OwnRelays(ctx context.Context) ([]string, error) {
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	found, err := c.own(ctx, account.PublicKey, relayListKind)
	if err != nil && found.event == nil {
		return nil, err
	}
	addresses := []string{}
	if found.event != nil {
		for _, tag := range found.event.Tags {
			if address, read, write := parseRelayTag(tag); (read || write) && !slices.Contains(addresses, address) {
				addresses = append(addresses, address)
			}
		}
	} else if len(found.missing) > 0 {
		return nil, errors.Join(found.missing...)
	}
	return addresses, nil
}

// PublishRelays replaces the relays in the user's list. New ones are for both
// reading and writing, while others keep what they were for.
func (c *Client) PublishRelays(ctx context.Context, addresses []string) error {
	account, err := c.Data.Account()
	if err != nil {
		return err
	}
	var wanted []string
	for _, raw := range addresses {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		address, err := nostr.NormalizeURL(raw)
		if err != nil {
			return err
		}
		if !slices.Contains(wanted, address) {
			wanted = append(wanted, address)
		}
	}
	event, err := c.changeOwn(ctx, account, ownChange{kind: relayListKind, name: "relay list", extra: wanted, edit: func(t *nostr.Template) (bool, error) {
		var tags []nostr.Tag
		listed := map[string]bool{}
		for _, tag := range t.Tags {
			address, read, write := parseRelayTag(tag)
			if len(tag) > 0 && tag[0] == "r" && !(read || write) {
				continue // not a usable address
			}
			if address != "" && !slices.Contains(wanted, address) {
				continue
			}
			listed[address] = true
			tags = append(tags, tag)
		}
		for _, address := range wanted {
			if !listed[address] {
				tags = append(tags, nostr.Tag{"r", address})
			}
		}
		t.Tags = tags
		return true, nil // also spreads an unchanged list to new relays
	}})
	if err == nil {
		c.rememberRelayList(account.PublicKey, parseRelayList(*event))
	}
	return err
}
