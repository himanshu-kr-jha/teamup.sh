package mailhost

import "context"

// CreateObject makes one of the engine's objects as the client's own calls
// do, for the fact tests, which make objects (a milter, a webhook for every
// event) that no exported call makes yet.
func (c *Client) CreateObject(ctx context.Context, typ string, obj map[string]any) (string, error) {
	id, _, err := c.create(ctx, typ, obj, "")
	return id, err
}

// Object reads one of the engine's objects whole, for the tests that check
// what Apply wrote.
func (c *Client) Object(ctx context.Context, typ, id string) (map[string]any, error) {
	var list []map[string]any
	if err := c.getInto(ctx, typ, map[string]any{"ids": []string{id}}, &list); err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// Same compares an engine value with a wanted one as Apply does.
var Same = same
