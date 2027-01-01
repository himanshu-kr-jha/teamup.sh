package presence

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// rosterTTL is how long one organization's availability list is reused.
//
// Every open tab of an older client reads the whole list after every change,
// and every tab reads it after a reconnect, all at the same moment. Building
// it is a leave query, a users query and a Redis read per person, so a storm
// of a thousand tabs used to be a thousand of each. Kept for a second and a
// half, with concurrent readers waiting for the one build in flight, a storm
// costs one. Any change to anybody's status in the organization drops it (see
// Forget), so what is reused is never older than the last change.
const rosterTTL = 1500 * time.Millisecond

// rosterCache keeps the list per organization and date: "on leave today"
// depends on whose today, and a company spans two dates for part of each day.
type rosterCache struct {
	mu      sync.Mutex
	entries map[rosterKey]*rosterEntry
	// gens counts changes per organization; an entry built before the latest
	// one is not used, even if it is still being built.
	gens map[uuid.UUID]uint64
}

type rosterKey struct {
	org   uuid.UUID
	today string
}

type rosterEntry struct {
	done   chan struct{}
	people []PersonAvailability
	err    error
	at     time.Time
	gen    uint64
}

// cachedAvailability is ListOrgAvailability through the cache. The slice is
// shared between callers and must not be changed.
func (s *Service) cachedAvailability(ctx context.Context, orgID uuid.UUID, today string) ([]PersonAvailability, error) {
	c := &s.roster
	key := rosterKey{orgID, today}

	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[rosterKey]*rosterEntry{}
		c.gens = map[uuid.UUID]uint64{}
	}
	gen := c.gens[orgID]
	if e, ok := c.entries[key]; ok && e.gen == gen {
		select {
		case <-e.done:
			if e.err == nil && time.Since(e.at) < rosterTTL {
				c.mu.Unlock()
				return e.people, nil
			}
		default:
			// Being built: wait for it rather than build it again.
			c.mu.Unlock()
			select {
			case <-e.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if e.err != nil {
				return nil, e.err
			}
			return e.people, nil
		}
	}
	e := &rosterEntry{done: make(chan struct{}), gen: gen}
	c.entries[key] = e
	// Dates of the day before yesterday are of no more use to anybody.
	for k, old := range c.entries {
		if k.org == orgID && old != e && old.gen != gen {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()

	// Built on its own context: other callers are waiting for it, and one of
	// them going away must not fail the rest.
	buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	e.people, e.err = s.ListOrgAvailability(buildCtx, orgID, today)
	cancel()
	e.at = time.Now()
	close(e.done)

	if e.err != nil {
		c.mu.Lock()
		if c.entries[key] == e {
			delete(c.entries, key)
		}
		c.mu.Unlock()
	}
	return e.people, e.err
}

// Forget drops an organization's cached list, because somebody's status in it
// has just changed. Wired to the hub, which sees every change, this process's
// and the other replicas'.
func (s *Service) Forget(orgID string) {
	id, err := uuid.Parse(orgID)
	if err != nil {
		return
	}
	c := &s.roster
	c.mu.Lock()
	if c.gens == nil {
		c.entries = map[rosterKey]*rosterEntry{}
		c.gens = map[uuid.UUID]uint64{}
	}
	c.gens[id]++
	c.mu.Unlock()
}

// CachedOrgAvailability is everybody in the organization, as the list
// endpoint answers. See rosterTTL.
func (s *Service) CachedOrgAvailability(ctx context.Context, orgID uuid.UUID, today string) ([]PersonAvailability, error) {
	return s.cachedAvailability(ctx, orgID, today)
}

// LookupAvailability is the people asked for, from the same list: what a
// client showing a few people reads, rather than the whole organization.
// Somebody not in the organization is simply not in the answer.
func (s *Service) LookupAvailability(ctx context.Context, orgID uuid.UUID, today string, ids []uuid.UUID) ([]PersonAvailability, error) {
	people, err := s.cachedAvailability(ctx, orgID, today)
	if err != nil {
		return nil, err
	}
	want := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	out := make([]PersonAvailability, 0, len(ids))
	for _, p := range people {
		if _, ok := want[p.UserID]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}
