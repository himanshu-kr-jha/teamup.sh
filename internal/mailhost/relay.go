package mailhost

import (
	"context"
	"encoding/json"
	"fmt"
)

// RelayRouteName is the outbound route TeamUp makes when an organization
// sends through a relay (a smarthost such as Amazon SES or Postmark).
const RelayRouteName = "teamup-relay"

// Relay is a smarthost all outbound mail goes through.
type Relay struct {
	Host     string
	Port     int
	Username string
	Secret   string
	// ImplicitTLS is TLS from the first byte (port 465); otherwise the
	// engine upgrades with STARTTLS.
	ImplicitTLS bool
}

// RelayRoute is the relay route as the engine reports it, without its secret.
type RelayRoute struct {
	ID          string
	Host        string
	Port        int
	ImplicitTLS bool
	// AuthType is the @type of the route's authentication ("Basic" when it
	// signs in with a user name and password, "None" otherwise).
	AuthType string
	Username string
}

type routeObject struct {
	ID          string `json:"id"`
	Type        string `json:"@type"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	ImplicitTLS bool   `json:"implicitTls"`
	Auth        struct {
		Type     string `json:"@type"`
		Username string `json:"username"`
	} `json:"auth"`
}

func (c *Client) routes(ctx context.Context) ([]routeObject, error) {
	var list []routeObject
	if err := c.getInto(ctx, "x:MtaRoute", map[string]any{"ids": nil}, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// RelayRoute reads TeamUp's relay route, or ErrNotFound when there is none.
func (c *Client) RelayRoute(ctx context.Context) (*RelayRoute, error) {
	list, err := c.routes(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.Name == RelayRouteName {
			return &RelayRoute{ID: r.ID, Host: r.Host, Port: r.Port, ImplicitTLS: r.ImplicitTLS, AuthType: r.Auth.Type, Username: r.Auth.Username}, nil
		}
	}
	return nil, fmt.Errorf("%w: route %s", ErrNotFound, RelayRouteName)
}

// routeExpression sends local mail to local delivery and everything else to
// the named route.
func routeExpression(route string) map[string]any {
	return map[string]any{
		"match": map[string]any{"0": map[string]any{"if": "is_local_domain(rcpt_domain)", "then": "'local'"}},
		"else":  "'" + route + "'",
	}
}

// OutboundRoute is the name of the route the engine sends outside mail by.
func (c *Client) OutboundRoute(ctx context.Context) (string, error) {
	s, err := c.Singleton(ctx, "x:MtaOutboundStrategy")
	if err != nil {
		return "", err
	}
	var strategy struct {
		Route struct {
			Else string `json:"else"`
		} `json:"route"`
	}
	raw, _ := json.Marshal(s)
	if err := json.Unmarshal(raw, &strategy); err != nil {
		return "", err
	}
	name := strategy.Route.Else
	if len(name) >= 2 && name[0] == '\'' && name[len(name)-1] == '\'' {
		name = name[1 : len(name)-1]
	}
	return name, nil
}

// SetRelay sends all outbound mail through r, or, with r nil, directly again
// by the default route (DefaultRoute, normally the engine's own "mx"). The
// change takes effect at once.
func (c *Client) SetRelay(ctx context.Context, r *Relay, defaultRoute string) error {
	if defaultRoute == "" {
		defaultRoute = "mx"
	}
	existing, err := c.RelayRoute(ctx)
	if err != nil && !isNotFound(err) {
		return err
	}
	if r == nil {
		if err := c.update(ctx, "x:MtaOutboundStrategy", "singleton", map[string]any{"route": routeExpression(defaultRoute)}); err != nil {
			return err
		}
		if existing != nil {
			if err := c.destroy(ctx, "x:MtaRoute", []string{existing.ID}, ""); err != nil {
				return err
			}
		}
		return c.Reload(ctx)
	}
	auth := map[string]any{"@type": "None"}
	if r.Username != "" {
		auth = map[string]any{
			"@type":    "Basic",
			"username": r.Username,
			"secret":   map[string]any{"@type": "Value", "secret": r.Secret},
		}
	}
	route := map[string]any{
		"host":        r.Host,
		"port":        r.Port,
		"implicitTls": r.ImplicitTLS,
		"auth":        auth,
	}
	if existing == nil {
		route["@type"] = "Relay"
		route["name"] = RelayRouteName
		route["description"] = "TeamUp: the organization's relay"
		if _, _, err := c.create(ctx, "x:MtaRoute", route, ""); err != nil {
			return err
		}
	} else if err := c.update(ctx, "x:MtaRoute", existing.ID, route); err != nil {
		return err
	}
	if err := c.update(ctx, "x:MtaOutboundStrategy", "singleton", map[string]any{"route": routeExpression(RelayRouteName)}); err != nil {
		return err
	}
	return c.Reload(ctx)
}
