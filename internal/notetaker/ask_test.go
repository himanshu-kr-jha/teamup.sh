package notetaker

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

// The model that writes the minutes also writes stand-up drafts. It needs no
// speech to text, only the model, and the administrator's switch.
func TestTheModelIsReadyWithoutSpeechToTextButNotWhenSwitchedOff(t *testing.T) {
	cases := []struct {
		name string
		set  Settings
		want bool
	}{
		{"off", Settings{Enabled: false, LLMKey: "k"}, false},
		{"no key", Settings{Enabled: true}, false},
		{"claude without speech to text", Settings{Enabled: true, LLMKey: "k"}, true},
		{"openai needs a model", Settings{Enabled: true, LLMProvider: "openai", LLMKey: "k"}, false},
		{"own model", Settings{Enabled: true, LLMProvider: "openai-compatible", LLMBaseURL: "http://gpu/v1", LLMModel: "m"}, true},
	}
	for _, c := range cases {
		if got := c.set.ModelReady(); got != c.want {
			t.Errorf("%s: ModelReady = %v, want %v", c.name, got, c.want)
		}
	}
}

type memConfig struct{ set Settings }

func (m memConfig) GetConfigInto(_ context.Context, _ uuid.UUID, _ string, dst interface{}) error {
	*(dst.(*Settings)) = m.set
	return nil
}
func (m memConfig) SetConfig(context.Context, uuid.UUID, string, interface{}, bool) error { return nil }

func TestAskModelSaysSoWhenThereIsNoModel(t *testing.T) {
	s := &Service{config: memConfig{Settings{Enabled: false, LLMKey: "k"}}}
	if _, err := s.AskModel(context.Background(), uuid.New(), "system", "prompt"); !errors.Is(err, ErrNoModel) {
		t.Fatalf("switched off is ErrNoModel, got %v", err)
	}
}
