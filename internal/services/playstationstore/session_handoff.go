package playstationstore

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

type sessionScope struct {
	userID     string
	generation [32]byte
}

type sessionHandoff struct {
	tokens  session
	expires time.Time
}

type sessionHandoffs struct {
	mu      sync.Mutex
	entries map[sessionScope]sessionHandoff
}

// ForConnection scopes the in-process handoff to one user's encrypted
// credential generation. A replacement credential cannot take an old session.
func (c *Client) ForConnection(userID, encryptedCredentials string) *Client {
	scoped := *c
	scoped.scope = sessionScope{userID: userID, generation: sha256.Sum256([]byte(encryptedCredentials))}
	return &scoped
}

func (c *Client) offerConceptSession(tokens session) {
	if c.handoffs == nil || c.scope.userID == "" {
		return
	}
	cache := c.handoffs
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := time.Now()
	for scope, entry := range cache.entries {
		if !now.Before(entry.expires) {
			delete(cache.entries, scope)
		}
	}
	const maxHandoffs = 128
	if len(cache.entries) >= maxHandoffs {
		return
	}
	expires := now.Add(5 * time.Minute)
	scope := c.scope
	cache.entries[scope] = sessionHandoff{tokens: tokens, expires: expires}
	time.AfterFunc(time.Until(expires), func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if current, ok := cache.entries[scope]; ok && current.expires == expires {
			delete(cache.entries, scope)
		}
	})
}

func (c *Client) takeConceptSession() session {
	if c.handoffs == nil || c.scope.userID == "" {
		return session{}
	}
	c.handoffs.mu.Lock()
	defer c.handoffs.mu.Unlock()
	entry := c.handoffs.entries[c.scope]
	delete(c.handoffs.entries, c.scope)
	if time.Now().Before(entry.expires) {
		return entry.tokens
	}
	return session{}
}

// ConceptSession reuses the completed sync's session when available and
// refreshes it within the link group if the provider returns HTTP 401.
func (c *Client) ConceptSession(ctx context.Context, npsso string) (func(context.Context, string) (string, error), error) {
	tokens := c.takeConceptSession()
	if tokens.Access == "" {
		var err error
		tokens, err = c.startSession(ctx, npsso)
		if err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, titleID string) (link string, err error) {
		err = c.withSession(ctx, &tokens, func(ctx context.Context, access string) error {
			link, err = c.ResolveConceptID(ctx, access, titleID)
			return err
		})
		return link, err
	}, nil
}
