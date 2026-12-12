package workspacemcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/connectors"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/plugins"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

type refreshKey struct{ Workspace, Server uuid.UUID }

// errStaleRefresh means the owner reconnected while a refresh was in flight, so the refreshed bundle was not saved.
var errStaleRefresh = errors.New("workspacemcp: stored sign-in changed during refresh")

// pluginSource prepares the sign-in source for a plugin row, or nil for any other server. A row already marked
// needs_reconnect fails here, before any request.
func (b *Broker) pluginSource(run middleware.Role, row brokerRow, c Config) (*refresher, error) {
	name := row.Name
	if row.PluginSlug != nil {
		if app, err := plugins.Lookup(*row.PluginSlug); err == nil {
			name = app.Name
		}
	}
	if row.ConnectionStatus == "needs_reconnect" {
		return nil, &NeedsReconnect{name}
	}
	if c.OAuth == nil {
		return nil, nil
	}
	lock, _ := b.refreshLocks.LoadOrStore(refreshKey{row.WorkspaceID, row.ID}, &sync.Mutex{})
	hc := connectors.Guarded()
	if b.Keys.HTTP != nil {
		clone := *b.Keys.HTTP
		hc = &clone
	}
	ws, id, actor := row.WorkspaceID, row.ID, run.AgentRunID
	slug := ""
	if row.PluginSlug != nil {
		slug = *row.PluginSlug
	}
	return &refresher{
		mu: lock.(*sync.Mutex), hc: hc, now: time.Now, name: name,
		load: func(ctx context.Context) (Config, int64, bool, error) {
			var cfg Config
			var revision int64
			var reconnect bool
			err := b.Store.InWorkspace(ctx, ws, actor, func(tx *store.Tx) error {
				r, err := tx.Q.GetWorkspaceMCPServerSealed(ctx, db.GetWorkspaceMCPServerSealedParams{WorkspaceID: ws, ID: id})
				if err != nil {
					return err
				}
				raw, err := b.Keys.Open(ws, resource(id), r.ConfigCiphertext)
				if err != nil {
					return err
				}
				revision, reconnect = r.Revision, r.ConnectionStatus == "needs_reconnect"
				return json.Unmarshal([]byte(raw), &cfg)
			})
			return cfg, revision, reconnect, err
		},
		save: func(ctx context.Context, next Config, revision int64) error {
			raw, err := json.Marshal(next)
			if err != nil {
				return err
			}
			sealed, err := b.Keys.Seal(ws, resource(id), string(raw))
			if err != nil {
				return err
			}
			return b.Store.InWorkspace(ctx, ws, actor, func(tx *store.Tx) error {
				n, err := tx.Q.SaveRefreshedPluginConfig(ctx, db.SaveRefreshedPluginConfigParams{WorkspaceID: ws, ID: id, ExpectedRevision: revision, ConfigCiphertext: sealed})
				if err != nil {
					return err
				}
				if n == 0 {
					// The owner reconnected meanwhile, so the fresher sign-in wins; token() reloads it.
					return errStaleRefresh
				}
				return nil
			})
		},
		expire: func(ctx context.Context) error {
			err := b.Store.InWorkspace(ctx, ws, actor, func(tx *store.Tx) error {
				if _, err := tx.Q.MarkPluginNeedsReconnect(ctx, db.MarkPluginNeedsReconnectParams{WorkspaceID: ws, ID: id}); err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						return nil // already marked
					}
					return err
				}
				if err := tx.Q.LockWorkspaceEvents(ctx, ws); err != nil {
					return err
				}
				return tx.Emit(ctx, "plugin.needs_reconnect", nil, store.System, map[string]any{"slug": slug, "server_id": id})
			})
			// The caller holds its own session's lock, so the sessions close from another goroutine. They close even if
			// the mark failed: the vendor has refused the sign-in either way.
			go b.CloseConnector(ws, id)
			return err
		},
	}, nil
}
