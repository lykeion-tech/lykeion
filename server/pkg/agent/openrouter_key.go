package agent

import (
	"bytes"
	"io"
	"os"
	"strings"
)

// openRouterKeyBlank stands where a run printed the person's OpenRouter key.
// The agent's shell can read the key from OpenCode's environment, and a
// transcript is read by the whole workspace. Like the door token's, this
// catches the key as it is, not one the agent rewrote.
const openRouterKeyBlank = "[OpenRouter key]"

// openRouterKeyEnv is where OpenCode, and the commands its agent runs, find
// the key.
const openRouterKeyEnv = "OPENROUTER_API_KEY"

// OpenRouterKeyProblem says why a file that holds the key is not saved.
const OpenRouterKeyProblem = "it contains your OpenRouter key, which the whole workspace could then read; remove the key from the file"

// OpenRouterKeyInEnv is the key this process was started with, for lyk
// commands an agent runs.
func OpenRouterKeyInEnv() string { return os.Getenv(openRouterKeyEnv) }

// HoldsOpenRouterKey reports whether f contains key, and leaves f at its
// start. Like the blanking, it finds the key as it is: not one the agent
// encoded, or one in a compressed file.
func HoldsOpenRouterKey(f io.ReadSeeker, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	buf := make([]byte, 64<<10+len(key))
	kept := 0
	for {
		n, err := f.Read(buf[kept:])
		seen := buf[:kept+n]
		if bytes.Contains(seen, []byte(key)) {
			_, err := f.Seek(0, io.SeekStart)
			return true, err
		}
		if err == io.EOF {
			_, err := f.Seek(0, io.SeekStart)
			return false, err
		}
		if err != nil {
			return false, err
		}
		// The key can lie across two reads.
		kept = copy(buf, seen[max(0, len(seen)-len(key)+1):])
	}
}

// BlankOpenRouterKey is text with the key blanked out.
func BlankOpenRouterKey(text, key string) string {
	if key == "" {
		return text
	}
	return strings.ReplaceAll(text, key, openRouterKeyBlank)
}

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
