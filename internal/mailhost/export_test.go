package mailhost

import "context"

// CreateObject makes one of the engine's objects as the client's own calls
// do, for the fact tests, which make objects (a milter, a webhook for every
// event) that no exported call makes yet.
func (c *Client) CreateObject(ctx context.Context, typ string, obj map[string]any) (string, error) {
	id, _, err := c.create(ctx, typ, obj, "")
	return id, err
}
