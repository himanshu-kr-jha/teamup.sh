package feeds

import (
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RegisterRoutes adds the management API to the signed-in group.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	rg.GET("/feed-catalogue", h.catalogue)
	rg.GET("/feeds", h.list)
	rg.POST("/feeds", h.create)
	rg.GET("/feeds/:id", h.get)
	rg.PATCH("/feeds/:id", h.update)
	rg.DELETE("/feeds/:id", h.delete)
	rg.POST("/feeds/:id/token", h.replaceToken)
	rg.POST("/feeds/:id/test", h.test)
	rg.GET("/feeds/:id/events", h.events)
	rg.GET("/feeds/:id/destinations", h.destinations)
	rg.POST("/feeds/:id/destinations", h.addDestination)
	rg.PATCH("/feeds/:id/destinations/:destinationId", h.updateDestination)
	rg.DELETE("/feeds/:id/destinations/:destinationId", h.removeDestination)
	rg.GET("/feed-destinations", h.destinationChoices)
	rg.GET("/feed-repositories", h.repositories)
}

// RegisterHook adds the hook tools post to. It needs no session: the token
// in its path is the feed's secret.
func RegisterHook(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	rg.POST("/hooks/:token", h.hook)
}

type handler struct{ s *Service }

func (h *handler) catalogue(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"groups": CatalogueGroups()})
}

// actor is who is asking, from the session.
func actor(c *gin.Context) (Actor, bool) {
	user := auth.GetUserFromContext(c)
	orgID, orgErr := uuid.Parse(user.OrgID)
	userID, userErr := uuid.Parse(user.UserID)
	if orgErr != nil || userErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return Actor{}, false
	}
	return Actor{OrgID: orgID, UserID: userID, OrgAdmin: user.Can(auth.PermChannelsAll)}, true
}

// feedID is the path's feed. One that is not an id is not found, as a feed
// the asker may not manage is.
func feedID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, errFeedNotFound, "")
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) list(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	if c.Query("mine") == "true" {
		feeds, err := h.s.ListMine(c.Request.Context(), a)
		if err != nil {
			httpx.Error(c, err, "Your feeds could not be loaded.")
			return
		}
		c.JSON(http.StatusOK, gin.H{"feeds": feeds})
		return
	}
	var channelID *uuid.UUID
	if raw := c.Query("channelId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Error(c, apperrors.New(apperrors.CodeNotFound, "channel not found"), "")
			return
		}
		channelID = &id
	}
	feeds, err := h.s.List(c.Request.Context(), a, channelID)
	if err != nil {
		httpx.Error(c, err, "Feeds could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"feeds": feeds})
}

func (h *handler) create(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	var in CreateInput
	if !httpx.Bind(c, &in) {
		return
	}
	f, secrets, err := h.s.Create(c.Request.Context(), a, in)
	if err != nil {
		httpx.Error(c, err, "The feed could not be made.")
		return
	}
	body := gin.H{"feed": f, "url": secrets.URL}
	if secrets.Secret != "" {
		body["secret"] = secrets.Secret
	}
	c.JSON(http.StatusCreated, body)
}

func (h *handler) get(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	f, err := h.s.Get(c.Request.Context(), a, id)
	if err != nil {
		httpx.Error(c, err, "The feed could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"feed": f})
}

func (h *handler) update(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	var in UpdateInput
	if !httpx.Bind(c, &in) {
		return
	}
	f, secrets, err := h.s.Update(c.Request.Context(), a, id, in)
	if err != nil {
		httpx.Error(c, err, "The feed could not be changed.")
		return
	}
	body := gin.H{"feed": f}
	if secrets != nil && secrets.Secret != "" {
		body["secret"] = secrets.Secret
	}
	c.JSON(http.StatusOK, body)
}

func (h *handler) delete(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	if err := h.s.Delete(c.Request.Context(), a, id); err != nil {
		httpx.Error(c, err, "The feed could not be deleted.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) replaceToken(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	f, secrets, err := h.s.ReplaceToken(c.Request.Context(), a, id)
	if err != nil {
		httpx.Error(c, err, "The feed's address could not be replaced.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"feed": f, "url": secrets.URL})
}

func (h *handler) test(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	e, err := h.s.SendTest(c.Request.Context(), a, id)
	if err != nil {
		httpx.Error(c, err, "The test event could not be sent.")
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"event": e})
}

func (h *handler) events(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	limit := defEventsLimit
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxEventsLimit {
			httpx.Error(c, apperrors.Field(apperrors.CodeValidation, "limit", "limit is 1 to 200."), "")
			return
		}
		limit = n
	}
	events, err := h.s.Events(c.Request.Context(), a, id, limit)
	if err != nil {
		httpx.Error(c, err, "The feed's events could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": events})
}

// destinationID is the path's destination of the feed. One that is not an id
// is not found.
func destinationID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("destinationId"))
	if err != nil {
		httpx.Error(c, errDestinationNotFound, "")
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) destinations(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	ds, err := h.s.Destinations(c.Request.Context(), a, id)
	if err != nil {
		httpx.Error(c, err, "The feed's destinations could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"destinations": ds})
}

func (h *handler) addDestination(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	var in DestinationInput
	if !httpx.Bind(c, &in) {
		return
	}
	f, d, err := h.s.AddDestination(c.Request.Context(), a, id, in)
	if err != nil {
		httpx.Error(c, err, "The destination could not be added.")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"feed": f, "destination": d})
}

func (h *handler) updateDestination(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	dest, ok := destinationID(c)
	if !ok {
		return
	}
	var in DestinationUpdate
	if !httpx.Bind(c, &in) {
		return
	}
	f, d, err := h.s.UpdateDestination(c.Request.Context(), a, id, dest, in)
	if err != nil {
		httpx.Error(c, err, "The destination could not be changed.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"feed": f, "destination": d})
}

func (h *handler) removeDestination(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := feedID(c)
	if !ok {
		return
	}
	dest, ok := destinationID(c)
	if !ok {
		return
	}
	if err := h.s.RemoveDestination(c.Request.Context(), a, id, dest); err != nil {
		httpx.Error(c, err, "The destination could not be removed.")
		return
	}
	c.Status(http.StatusNoContent)
}

// destinationChoices is GET /api/feed-destinations: what the asker may send a feed to.
func (h *handler) destinationChoices(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	out, err := h.s.DestinationChoices(c.Request.Context(), a)
	if err != nil {
		httpx.Error(c, err, "The destinations could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, out)
}

// repositories is GET /api/feed-repositories?source=github&channelId=<id>.
func (h *handler) repositories(c *gin.Context) {
	a, ok := actor(c)
	if !ok {
		return
	}
	var channelID *uuid.UUID
	if raw := c.Query("channelId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Error(c, apperrors.New(apperrors.CodeNotFound, "channel not found"), "")
			return
		}
		channelID = &id
	}
	src, err := h.s.Repositories(c.Request.Context(), a, c.Query("source"), channelID)
	if err != nil {
		httpx.Error(c, err, "The repositories could not be loaded.")
		return
	}
	c.JSON(http.StatusOK, src)
}

// hook is POST /api/hooks/:token.
func (h *handler) hook(c *gin.Context) {
	if c.Request.ContentLength > MaxHookBody {
		hookError(c, ErrTooLarge)
		return
	}
	token := c.Param("token")
	if !LooksLikeToken(token) {
		hookError(c, ErrUnknownToken)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, MaxHookBody+1))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || len(body) > MaxHookBody {
		hookError(c, ErrTooLarge)
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the body could not be read"})
		return
	}
	r, err := h.s.Receive(c.Request.Context(), token, Incoming{Header: c.Request.Header, Body: body})
	if err != nil {
		hookError(c, err)
		return
	}
	status := http.StatusAccepted
	if r.Duplicate {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"id": r.ID, "state": r.State, "duplicate": r.Duplicate})
}

// hookError answers a refused event, as section 3.1 of the design lists.
func hookError(c *gin.Context, err error) {
	var tooMany *TooManyError
	switch {
	case errors.Is(err, ErrUnknownToken):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrUnverified):
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
	case errors.Is(err, ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": err.Error()})
	case errors.Is(err, ErrBatch):
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": err.Error()})
	case errors.As(err, &tooMany):
		secs := int(math.Ceil(tooMany.Wait.Seconds()))
		if secs < 1 {
			secs = 1
		}
		c.Header("Retry-After", strconv.Itoa(secs))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
	case apperrors.HTTPStatus(err) == http.StatusBadRequest:
		c.JSON(http.StatusBadRequest, gin.H{"error": apperrors.GetMessage(err)})
	default:
		httpx.Error(c, err, "The event could not be received.")
	}
}
