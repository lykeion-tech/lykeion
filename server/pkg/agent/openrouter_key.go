package agent

import (
	"bytes"
	"strings"
)

// openRouterKeyBlank stands where a run printed the person's OpenRouter key.
// The agent's shell can read the key from OpenCode's environment, and a
// transcript is read by the whole workspace. Like the door token's, this
// catches the key as it is, not one the agent rewrote.
const openRouterKeyBlank = "[OpenRouter key]"

func blankKeyInMessages(key string, accept func(Message) error) func(Message) error {
	if key == "" || accept == nil {
		return accept
	}
	return func(m Message) error {
		m.Tool = strings.ReplaceAll(m.Tool, key, openRouterKeyBlank)
		m.Server = strings.ReplaceAll(m.Server, key, openRouterKeyBlank)
		m.Content = bytes.ReplaceAll(m.Content, []byte(key), []byte(openRouterKeyBlank))
		return accept(m)
	}
}

// blankKeyInResult covers the answer, the model names and the error, which
// quotes what the CLI reported.
func blankKeyInResult(key string, s *Session) *Session {
	if key == "" {
		return s
	}
	done := make(chan Result, 1)
	go func() {
		defer close(done)
		res, ok := <-s.Done
		if !ok {
			return
		}
		res.Output = strings.ReplaceAll(res.Output, key, openRouterKeyBlank)
		res.Model = strings.ReplaceAll(res.Model, key, openRouterKeyBlank)
		for i := range res.Usage {
			res.Usage[i].Model = strings.ReplaceAll(res.Usage[i].Model, key, openRouterKeyBlank)
		}
		if res.Err != nil && strings.Contains(res.Err.Error(), key) {
			res.Err = blankedError{res.Err, key}
		}
		done <- res
	}()
	return &Session{Messages: s.Messages, Done: done}
}

// blankedError is an error whose text held the key.
type blankedError struct {
	err error
	key string
}

func (e blankedError) Error() string {
	return strings.ReplaceAll(e.err.Error(), e.key, openRouterKeyBlank)
}
func (e blankedError) Unwrap() error { return e.err }
