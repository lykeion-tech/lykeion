package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
	"lykeion/server/internal/storageinfo"
)

// describeItems adds what only the running daemon knows to a measurement:
// which items a running agent holds and which study each folder belongs to.
// It sorts items by size and keeps at most storageinfo.MaxItems, summing the
// rest into one "other" item.
func (d *daemon) describeItems(s *storageinfo.Snapshot) {
	d.mu.Lock()
	active := make(map[string]bool, len(d.active))
	for name := range d.active {
		active[name] = true
	}
	refs := append([]runtimeRef(nil), d.refs...)
	d.mu.Unlock()
	for i := range s.Items {
		it := &s.Items[i]
		name, ok := strings.CutPrefix(it.Key, "workspaces/")
		if !ok {
			continue
		}
		it.InUse = active[name]
		switch it.Kind {
		case storageinfo.KindAttempt:
			if run, ok := attemptRun(name); ok {
				it.AgentRunID = &run
			}
		case storageinfo.KindStudy:
			key := strings.TrimPrefix(name, "scope-")
			for _, ref := range refs {
				if run, ok := scopeRun(d.cfg.StateDir, ref.WorkspaceID, key); ok {
					ws := ref.WorkspaceID
					it.WorkspaceID, it.AgentRunID = &ws, &run
					break
				}
			}
		}
	}
	sort.SliceStable(s.Items, func(a, b int) bool { return s.Items[a].Bytes > s.Items[b].Bytes })
	if len(s.Items) > storageinfo.MaxItems {
		rest := storageinfo.Item{Key: "other", Kind: storageinfo.KindOther, Complete: true}
		for _, it := range s.Items[storageinfo.MaxItems-1:] {
			rest.Bytes += it.Bytes
			if rest.Path == "" {
				rest.Path = filepath.Dir(it.Path)
			}
			if !it.Complete {
				rest.Complete, rest.Error = false, "some entries could not be measured"
			}
		}
		if rest.Path == "" || rest.Path == "." {
			rest.Path = "/"
		}
		s.Items = append(s.Items[:storageinfo.MaxItems-1], rest)
	}
}

// scopeRun reads the last agent run from a study folder's session record.
func scopeRun(stateDir string, ws uuid.UUID, key string) (uuid.UUID, bool) {
	data, err := os.ReadFile(filepath.Join(sessionsDir(stateDir, ws), key+".json"))
	if err != nil {
		return uuid.Nil, false
	}
	var rec struct {
		AgentRun uuid.UUID `json:"agent_run_id"`
	}
	if json.Unmarshal(data, &rec) != nil || rec.AgentRun == uuid.Nil {
		return uuid.Nil, false
	}
	return rec.AgentRun, true
}
