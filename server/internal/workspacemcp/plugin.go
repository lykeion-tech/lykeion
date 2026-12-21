package workspacemcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// AnyRevision lets SavePlugin replace the stored sign-in whatever its revision (the OAuth callback does not know it).
const AnyRevision int64 = -1

// ErrManagedByPlugin is returned when a custom-connector call targets a server a plugin owns.
var ErrManagedByPlugin = errors.New("this connector is managed from Plugins")

// PluginRow is one connected plugin as the plugins API reports it: metadata only. Secret values (keys, tokens)
// never leave this package through it; SavedHeaders and SavedEnv name the fields that hold one.
type PluginRow struct {
	ID              uuid.UUID
	Slug            string
	AuthKind        string
	Status          string // connected | needs_reconnect
	Revision        int64
	ConnectedBy     uuid.UUID
	ConnectedByName string
	ConnectedAt     time.Time
	Tenant          string
	SavedHeaders    []string // header names with a saved value
	SavedEnv        []string // env names with a saved value
}

// describe fills the non-secret parts of c into the row.
func (row *PluginRow) describe(c Config) {
	row.Tenant, row.SavedHeaders, row.SavedEnv = c.Tenant, nil, nil
	for k, v := range c.Headers {
		if v != "" {
			row.SavedHeaders = append(row.SavedHeaders, k)
		}
	}
	for k, v := range c.Env {
		if v != "" {
			row.SavedEnv = append(row.SavedEnv, k)
		}
	}
	slices.Sort(row.SavedHeaders)
	slices.Sort(row.SavedEnv)
}

// DeletedPlugin is what DeletePlugin removed: the row id and, for an OAuth plugin, the sign-in to revoke.
type DeletedPlugin struct {
	ID    uuid.UUID
	OAuth *OAuthBundle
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

// Plugins lists the workspace's connected plugins; any member may read. Configs are opened here only to describe
// them, in one query.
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
			c, err := s.open(ws, r.ID, r.ConfigCiphertext)
			if err != nil {
				return err
			}
			row.describe(c)
			out = append(out, row)
		}
		return nil
	})
	return out, safeError(err)
}

// PluginConfig returns one plugin's row and stored configuration for an owner or admin; pgx.ErrNoRows when not
// connected. The credentials form uses it to keep fields the caller left out.
func (s *Service) PluginConfig(ctx context.Context, ws, user uuid.UUID, slug string) (PluginRow, Config, error) {
	var out PluginRow
	var c Config
	err := s.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		if err := member(ctx, tx, user, true); err != nil {
			return err
		}
		r, err := tx.Q.LockPluginServer(ctx, db.LockPluginServerParams{WorkspaceID: ws, PluginSlug: &slug})
		if err != nil {
			return err
		}
		out = pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
		if c, err = s.open(ws, r.ID, r.ConfigCiphertext); err != nil {
			return err
		}
		out.describe(c)
		return nil
	})
	return out, c, safeError(err)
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
			if _, err := tx.Q.SetWorkspaceAvailability(ctx, db.SetWorkspaceAvailabilityParams{WorkspaceID: ws, Kind: "mcp", ResourceID: r.ID.String(), Enabled: true, UpdatedBy: user}); err != nil {
				return err
			}
			created = true
			out = pluginRow(r.ID, r.PluginSlug, r.AuthKind, r.ConnectionStatus, r.Revision, r.CreatedBy, r.UpdatedAt)
			out.describe(c)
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
		out.describe(c)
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

// DeletePlugin removes a plugin's server row at the revision the caller saw. Only once the row is deleted does it
// return the row's OAuth sign-in, so the caller revokes tokens of a plugin that is really gone and never of one a
// concurrent change kept.
func (s *Service) DeletePlugin(ctx context.Context, ws, user uuid.UUID, slug string, expected int64) (DeletedPlugin, error) {
	var out DeletedPlugin
	if expected < 1 {
		return out, ErrInvalid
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
		if err := emitPlugin(ctx, tx, "plugin.disconnected", user, slug, locked.ID); err != nil {
			return err
		}
		out.ID = locked.ID
		// Revocation is best effort, so a config that does not open must not keep the plugin connected.
		if c, err := s.open(ws, locked.ID, locked.ConfigCiphertext); err == nil {
			out.OAuth = c.OAuth
		}
		return nil
	})
	var stale *StaleRevision
	if errors.As(err, &stale) {
		return DeletedPlugin{}, err
	}
	if err != nil {
		return DeletedPlugin{}, safeError(err)
	}
	return out, nil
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
