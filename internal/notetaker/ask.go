package notetaker

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// The model that writes the minutes is also asked for other short pieces of
// writing, such as a person's stand-up draft (calls/standup_drafts.go). It is
// the same model, key and address the administrator set for the minutes, and
// the same switch turns it off.

// ErrNoModel is an organization whose administrator has switched the
// note-taker off, or has not set up a model for it. Whoever asked writes
// without one.
var ErrNoModel = errors.New("no model is set up for writing")

// ModelReady says whether the model can be asked: the note-taker is switched
// on and its model is set up. Speech to text is not needed for writing.
func (s Settings) ModelReady() bool {
	switch {
	case !s.Enabled:
		return false
	case s.LLMProvider == "openai-compatible":
		return s.LLMBaseURL != "" && s.LLMModel != ""
	case s.LLMKey == "":
		return false
	case s.LLMProvider == "openai" && s.LLMModel == "":
		return false
	}
	return true
}

// ModelAvailable says whether AskModel would ask a model for the organization.
func (s *Service) ModelAvailable(ctx context.Context, orgID uuid.UUID) bool {
	set, err := s.Settings(ctx, orgID)
	return err == nil && set.ModelReady()
}

// AskModel asks the organization's model one question and returns its
// answer, or ErrNoModel when there is none to ask. It takes one of this
// server's turns at the model, as the minutes do, so drafts and minutes
// together never ask it more than MaxWriting things at once.
func (s *Service) AskModel(ctx context.Context, orgID uuid.UUID, system, prompt string) (string, error) {
	set, err := s.Settings(ctx, orgID)
	if err != nil {
		return "", err
	}
	if !set.ModelReady() {
		return "", ErrNoModel
	}
	if s.writing != nil {
		select {
		case s.writing <- struct{}{}:
			defer func() { <-s.writing }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return set.writer().Write(ctx, system, prompt)
}
