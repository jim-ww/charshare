package nostr

// DefaultRelays are used until the user configures others, and to find other
// people's relay lists. They're large and reliable, as a new install needs to
// reach at least one.
func DefaultRelays() []string {
	return []string{"wss://nos.lol", "wss://relay.primal.net", "wss://relay.snort.social", "wss://nostr.mom"}
}
