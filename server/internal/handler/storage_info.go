package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"lykeion/server/internal/middleware"
	"lykeion/server/internal/storageinfo"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

func storageCacheKey(owner uuid.UUID, daemon string) string {
	sum := sha256.Sum256([]byte(daemon))
	return "lyk:storage:" + owner.String() + ":" + hex.EncodeToString(sum[:])
}

func (h *H) reportStorage(w http.ResponseWriter, r *http.Request) {
	var in storageinfo.Report
	if err := readJSON(r, &in); err != nil || in.WorkspaceID == uuid.Nil || in.RuntimeID == uuid.Nil || strings.TrimSpace(in.DaemonID) == "" || len(in.DaemonID) > 256 || in.Snapshot.Validate() != nil {
		writeErr(w, 400, "valid storage snapshot and reporting identity required")
		return
	}
	in.Snapshot.ReceivedAt = time.Now().UTC()
	data, err := json.Marshal(in.Snapshot)
	if err != nil {
		fail(w, r, err)
		return
	}
	err = h.Store.InWorkspace(r.Context(), in.WorkspaceID, user(r), func(tx *store.Tx) error {
		if _, err := tx.Q.LockMember(r.Context(), db.LockMemberParams{WorkspaceID: in.WorkspaceID, UserID: user(r)}); err != nil {
			return err
		}
		rt, err := tx.Q.LockRuntime(r.Context(), db.LockRuntimeParams{WorkspaceID: in.WorkspaceID, ID: in.RuntimeID})
		if err != nil {
			return err
		}
		if rt.OwnerID != user(r) || rt.DaemonID != in.DaemonID {
			return pgx.ErrNoRows
		}
		if h.Limit.R == nil {
			return fmt.Errorf("storage cache unavailable")
		}
		return h.Limit.R.Set(r.Context(), storageCacheKey(user(r), in.DaemonID), data, 0).Err()
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *H) getStorage(w http.ResponseWriter, r *http.Request) {
	out := storageinfo.Response{Machines: []storageinfo.Machine{}}
	err := h.inWS(r, func(tx *store.Tx, ws, owner uuid.UUID) error {
		rows, err := tx.Q.ListRuntimes(r.Context(), ws)
		if err != nil {
			return err
		}
		byDaemon := map[string]int{}
		for _, rt := range rows {
			if rt.OwnerID != owner {
				continue
			}
			if i, ok := byDaemon[rt.DaemonID]; ok {
				m := &out.Machines[i]
				m.Online = m.Online || rt.Status == "online"
				if rt.LastSeenAt.After(m.LastSeenAt) {
					m.LastSeenAt = rt.LastSeenAt
				}
				continue
			}
			name := rt.DeviceName
			if rt.CustomName != nil && *rt.CustomName != "" {
				name = *rt.CustomName
			}
			m := storageinfo.Machine{DaemonID: rt.DaemonID, Name: name, Online: rt.Status == "online", LastSeenAt: rt.LastSeenAt}
			if h.Limit.R == nil {
				return fmt.Errorf("storage cache unavailable")
			}
			data, err := h.Limit.R.Get(r.Context(), storageCacheKey(owner, rt.DaemonID)).Bytes()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			if err == nil {
				var snapshot storageinfo.Snapshot
				if err = json.Unmarshal(data, &snapshot); err != nil {
					return err
				}
				for i := range snapshot.Filesystems {
					fs := &snapshot.Filesystems[i]
					fs.LowSpace = storageinfo.LowSpace(fs.AvailableBytes, fs.TotalBytes)
					m.LowSpace = m.LowSpace || fs.LowSpace
				}
				m.Snapshot = &snapshot
			}
			byDaemon[rt.DaemonID] = len(out.Machines)
			out.Machines = append(out.Machines, m)
		}
		return nil
	})
	if err == nil {
		owner := middleware.IdentityFrom(r.Context()).UserID
		for _, m := range out.Machines {
			if m.Snapshot != nil {
				if err = h.labelStorageItems(r.Context(), owner, m.Snapshot); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

var storageEnvironmentNames = map[string]string{"python": "Python", "r": "R", "julia": "Julia", "micromamba": "Conda", "lean": "Lean"}

// labelStorageItems names each item for the viewer. A study's title is read
// only inside a workspace the viewer belongs to, under that workspace's RLS.
func (h *H) labelStorageItems(ctx context.Context, viewer uuid.UUID, s *storageinfo.Snapshot) error {
	runs := map[uuid.UUID][]uuid.UUID{}
	for _, it := range s.Items {
		if it.Kind == storageinfo.KindStudy && it.WorkspaceID != nil && it.AgentRunID != nil {
			runs[*it.WorkspaceID] = append(runs[*it.WorkspaceID], *it.AgentRunID)
		}
	}
	titles := map[uuid.UUID]string{}
	outside := map[uuid.UUID]bool{}
	for ws, ids := range runs {
		err := h.Store.InWorkspace(ctx, ws, viewer, func(tx *store.Tx) error {
			if _, err := tx.Q.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: viewer}); err != nil {
				return err
			}
			rows, err := tx.Q.StorageStudyLabels(ctx, db.StorageStudyLabelsParams{WorkspaceID: ws, AgentRunIds: ids})
			for _, row := range rows {
				titles[row.AgentRunID] = row.Title
			}
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			outside[ws] = true
		} else if err != nil {
			return err
		}
	}
	for i := range s.Items {
		it := &s.Items[i]
		switch it.Kind {
		case storageinfo.KindStudy:
			it.Label = "Study folder"
			if it.WorkspaceID != nil && outside[*it.WorkspaceID] {
				it.Label = "Study in another workspace"
			} else if it.AgentRunID != nil && titles[*it.AgentRunID] != "" {
				it.Label = titles[*it.AgentRunID]
			}
		case storageinfo.KindAttempt:
			it.Label = "Interrupted run"
		case storageinfo.KindCache:
			it.Label = "Download cache"
		case storageinfo.KindBuilds:
			it.Label = "Coresearch builds"
		case storageinfo.KindChats:
			it.Label = "Coresearch chats"
		case storageinfo.KindEnvironment:
			it.Label = "Study environment"
			if name, ok := storageEnvironmentNames[filepath.Base(it.Path)]; ok {
				it.Label = name + " environment"
			}
		case storageinfo.KindState:
			it.Label = "Daemon state"
		default:
			it.Label = "Other files"
		}
	}
	return nil
}
