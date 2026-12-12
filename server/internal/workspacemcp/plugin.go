package workspacemcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/availability"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// AnyRevision lets SavePlugin replace the stored sign-in whatever its revision (the OAuth callback does not know it).
const AnyRevision int64 = -1

// ErrManagedByPlugin is returned when a custom-connector call targets a server a plugin owns.
var ErrManagedByPlugin = errors.New("this connector is managed from Plugins")

// PluginRow is one connected plugin as the plugins API reports it. Config stays on the server.
type PluginRow struct {
	ID              uuid.UUID
	Slug            string
	AuthKind        string
	Status          string // connected | needs_reconnect
	Revision        int64
	ConnectedBy     uuid.UUID
	ConnectedByName string
	ConnectedAt     time.Time
	Config          Config
}

func pluginRow(id uuid.UUID, slug *string, authKind, status string, revision int64, by uuid.UUID, at time.Time) PluginRow {
	row := PluginRow{ID: id, AuthKind: authKind, Status: status, Revision: revision, ConnectedBy: by, ConnectedAt: at}
	if slug != nil {
		row.Slug = *slug
	}
	return row
}

func emitPlugin(ctx context.Context, tx *store.Tx, typ string, user uuid.UUID, slug string, id uuid.UUID) error {
	return tx.Emit(ctx, typ, nil, store.User(user), map[string]any{"slug": slug, "server_id": id})
}

// Plugins lists the workspace's connected plugins with their opened configuration; any member may read.
func (s *Service) Plugins(ctx context.Context, ws, user uuid.UUID) ([]PluginRow, error) {
	out := []PluginRow{}
	err := s.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		if err := member(ctx, tx, user, false); err != nil {
			return err
		}
		rows, err := tx.Q.ListPluginServers(ctx, ws)
		if err != nil {
			return err
		}
		for _, r := range rows {
			row := pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
			row.ConnectedByName = r.ConnectedByName
			sealed, err := tx.Q.GetWorkspaceMCPServerConfig(ctx, db.GetWorkspaceMCPServerConfigParams{WorkspaceID: ws, ID: r.ID})
			if err != nil {
				return err
			}
			if row.Config, err = s.open(ws, r.ID, sealed); err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	return out, safeError(err)
}

// PluginConfig returns one plugin's stored configuration for an owner or admin; pgx.ErrNoRows when not connected.
func (s *Service) PluginConfig(ctx context.Context, ws, user uuid.UUID, slug string) (PluginRow, error) {
	var out PluginRow
	err := s.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		if err := member(ctx, tx, user, true); err != nil {
			return err
		}
		r, err := tx.Q.LockPluginServer(ctx, db.LockPluginServerParams{WorkspaceID: ws, PluginSlug: &slug})
		if err != nil {
			return err
		}
		out = pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
		out.Config, err = s.open(ws, r.ID, r.ConfigCiphertext)
		return err
	})
	return out, safeError(err)
}

func (s *Service) open(ws, id uuid.UUID, sealed []byte) (Config, error) {
	var c Config
	raw, err := s.Secrets.Open(ws, resource(id), sealed)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

// SavePlugin connects a plugin or replaces its sign-in. The row is named by the slug, so a custom connector with
// the same name makes the insert fail with ErrConflict. expected is the revision the caller saw (0: not connected)
// or AnyRevision. It reports whether the row was created.
func (s *Service) SavePlugin(ctx context.Context, ws, user uuid.UUID, slug, authKind string, expected int64, c Config) (PluginRow, bool, error) {
	var out PluginRow
	created := false
	// A local plugin's secret fields travel in Env, sealed like the rest of the config. The pack rule that keeps
	// secret-looking env names out of shared manifests does not apply here, so Env is left out of that check.
	probe := c
	probe.Env = nil
	transport, err := Validate(slug, probe)
	if err != nil {
		return out, false, err
	}
	if c.URL != "" && len(c.Env) > 0 {
		return out, false, ErrInvalid
	}
	err = s.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		if err := member(ctx, tx, user, true); err != nil {
			return err
		}
		locked, err := tx.Q.LockPluginServer(ctx, db.LockPluginServerParams{WorkspaceID: ws, PluginSlug: &slug})
		missing := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !missing {
			return err
		}
		switch {
		case missing && expected > 0:
			return &StaleRevision{0}
		case !missing && expected != AnyRevision && locked.Revision != expected:
			return &StaleRevision{locked.Revision}
		}
		if missing {
			id := uuid.New()
			sealed, err := s.seal(ws, id, c)
			if err != nil {
				return err
			}
			r, err := tx.Q.InsertPluginServer(ctx, db.InsertPluginServerParams{WorkspaceID: ws, ID: id, Name: slug, Transport: transport, ConfigCiphertext: sealed, CreatedBy: user, PluginSlug: &slug, AuthKind: authKind})
			if err != nil {
				return err
			}
			created = true
			out = pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
			return emitPlugin(ctx, tx, "plugin.connected", user, slug, r.ID)
		}
		sealed, err := s.seal(ws, locked.ID, c)
		if err != nil {
			return err
		}
		r, err := tx.Q.UpdatePluginServer(ctx, db.UpdatePluginServerParams{WorkspaceID: ws, ID: locked.ID, ExpectedRevision: locked.Revision, Transport: transport, ConfigCiphertext: sealed, AuthKind: authKind, CreatedBy: user})
		if err != nil {
			return err
		}
		out = pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
		event := "plugin.updated"
		if locked.ConnectionStatus == "needs_reconnect" || authKind == "oauth" {
			event = "plugin.connected"
		}
		return emitPlugin(ctx, tx, event, user, slug, r.ID)
	})
	var stale *StaleRevision
	if errors.As(err, &stale) {
		return out, created, err
	}
	return out, created, safeError(err)
}

// DeletePlugin removes a plugin's server row at the revision the caller saw.
func (s *Service) DeletePlugin(ctx context.Context, ws, user uuid.UUID, slug string, expected int64) error {
	if expected < 1 {
		return ErrInvalid
	}
	err := s.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		if err := member(ctx, tx, user, true); err != nil {
			return err
		}
		locked, err := tx.Q.LockPluginServer(ctx, db.LockPluginServerParams{WorkspaceID: ws, PluginSlug: &slug})
		if err != nil {
			return err
		}
		if locked.Revision != expected {
			return &StaleRevision{locked.Revision}
		}
		if _, err := tx.Q.DeleteWorkspaceMCPServer(ctx, db.DeleteWorkspaceMCPServerParams{WorkspaceID: ws, ID: locked.ID, ExpectedRevision: expected}); err != nil {
			return err
		}
		return emitPlugin(ctx, tx, "plugin.disconnected", user, slug, locked.ID)
	})
	var stale *StaleRevision
	if errors.As(err, &stale) {
		return err
	}
	return safeError(err)
}

// Availability reads the availability policy of a plugin's server (used by the plugins list).
func Availability(ctx context.Context, tx *store.Tx, id uuid.UUID) (availability.Policy, error) {
	return availability.Get(ctx, tx, "mcp", id.String())
}

// hasHeader reports whether the headers carry name, ignoring case.
func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}
