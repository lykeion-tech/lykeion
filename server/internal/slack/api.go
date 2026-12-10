// Package slack connects a workspace's own Slack app to Aristotle.
package slack

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	slackgo "github.com/slack-go/slack"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// DraftIn is a study draft asked for from Slack.
type DraftIn struct {
	Prompt, Priority string
}

// Drafter queues a study draft for a member; handler.H implements it.
type Drafter interface {
	SlackDraft(ctx context.Context, ws, user uuid.UUID, in DraftIn) (uuid.UUID, error)
}

// UserError is a refusal that is safe and useful to show in Slack as is.
type UserError string

func (e UserError) Error() string { return string(e) }

type Service struct {
	Store     *store.Store
	Key       []byte
	APIURL    string // "" = Slack itself
	Redis     *redis.Client
	AgentRuns *service.AgentRuns
	Drafter   Drafter
	PublicURL string
	// DeleteChat deletes a private lab chat and cancels its runs (set to
	// handler.DeleteLabChatInTx; slack cannot import handler).
	DeleteChat func(ctx context.Context, tx *store.Tx, user uuid.UUID, chat db.LabChat) error
	Plan       *plan.Service // nil limits nothing
	LeaseTTL   time.Duration // 0 = 30 s; shorter in tests

	holdFunc func(ctx context.Context, ws, id uuid.UUID) // tests stub hold
}

// Identity is what the two tokens say about the Slack app.
type Identity struct{ TeamID, TeamName, AppID, BotUserID string }

// httpClient bounds every Web API call; slack-go's default has no timeout.
// Socket Mode reuses it for apps.connections.open and dials the WebSocket
// with its own handshake timeout.
var httpClient = &http.Client{Timeout: 30 * time.Second}

func (s *Service) newClient(bot, app string) *slackgo.Client {
	opts := []slackgo.Option{slackgo.OptionAppLevelToken(app), slackgo.OptionHTTPClient(httpClient)}
	if s.APIURL != "" {
		opts = append(opts, slackgo.OptionAPIURL(strings.TrimRight(s.APIURL, "/")+"/"))
	}
	return slackgo.New(bot, opts...)
}

// client opens the installation's sealed bot token.
func (s *Service) client(inst db.SlackInstallation) (*slackgo.Client, error) {
	c, err := s.session(inst)
	if err != nil {
		return nil, err
	}
	return c.Client, nil
}

// session is a Slack client that remembers its tokens, so every error it
// returns through err() has them scrubbed.
type session struct {
	*slackgo.Client
	secrets []string
}

func (c *session) err(e error, extra ...string) error {
	return scrub(e, append(c.secrets, extra...)...)
}

func (s *Service) session(inst db.SlackInstallation) (*session, error) {
	bot, err := s.Open(inst.WorkspaceID, inst.ID, "bot", inst.BotTokenCiphertext)
	if err != nil {
		return nil, err
	}
	app, err := s.Open(inst.WorkspaceID, inst.ID, "app", inst.AppTokenCiphertext)
	if err != nil {
		return nil, err
	}
	return &session{s.newClient(bot, app), []string{bot, app}}, nil
}

// Verify checks the bot token with auth.test and the app token with
// apps.connections.open. Errors never contain either token.
func (s *Service) Verify(ctx context.Context, botToken, appToken string) (Identity, error) {
	// An app token reads xapp-1-<app id>-...; the app id keys the installation.
	parts := strings.Split(appToken, "-")
	if !strings.HasPrefix(botToken, "xoxb-") {
		return Identity{}, errors.New("The bot token starts with xoxb-")
	}
	if len(parts) < 4 || parts[0] != "xapp" || parts[2] == "" {
		return Identity{}, errors.New("The app token starts with xapp-")
	}
	c := s.newClient(botToken, appToken)
	a, err := c.AuthTestContext(ctx)
	if err != nil {
		return Identity{}, slackError(err, "bot", botToken, appToken)
	}
	if _, _, err := c.StartSocketModeContext(ctx); err != nil {
		return Identity{}, slackError(err, "app", botToken, appToken)
	}
	return Identity{TeamID: a.TeamID, TeamName: a.Team, AppID: parts[2], BotUserID: a.UserID}, nil
}

// slackError turns a Slack failure into a message that is safe to show.
func slackError(err error, which string, secrets ...string) error {
	switch msg := err.Error(); {
	case strings.Contains(msg, "invalid_auth"), strings.Contains(msg, "not_authed"),
		strings.Contains(msg, "token_revoked"), strings.Contains(msg, "account_inactive"):
		return errors.New("Slack rejected the " + which + " token")
	}
	return scrub(errors.New("Slack could not check the "+which+" token: "+err.Error()), secrets...)
}

// scrub removes every secret from err's text.
func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	return errors.New(msg)
}
