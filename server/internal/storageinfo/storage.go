// Package storageinfo describes private machine storage measurements.
package storageinfo

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Category struct {
	Key          string `json:"key"`
	Path         string `json:"path"`
	Bytes        int64  `json:"bytes"`
	Complete     bool   `json:"complete"`
	Error        string `json:"error,omitempty"`
	FilesystemID string `json:"filesystem_id,omitempty"`
}
type Filesystem struct {
	ID             string   `json:"id"`
	AvailableBytes int64    `json:"available_bytes"`
	TotalBytes     *int64   `json:"total_bytes,omitempty"` // nil from daemons before v0.2.9
	Paths          []string `json:"paths"`
	LowSpace       bool     `json:"low_space,omitempty"` // set by the server on read
}

type ItemKind string

const (
	KindStudy       ItemKind = "study"
	KindAttempt     ItemKind = "attempt"
	KindCache       ItemKind = "cache"
	KindBuilds      ItemKind = "builds"
	KindChats       ItemKind = "chats"
	KindEnvironment ItemKind = "environment"
	KindState       ItemKind = "state"
	KindOther       ItemKind = "other"
)

// MaxItems bounds a report; the daemon sums the rest into one KindOther item.
const MaxItems = 200

// Item is one top-level entry of a measured folder, so a person can find what
// to delete. WorkspaceID and AgentRunID let the server name the study.
type Item struct {
	Key          string     `json:"key"`
	Kind         ItemKind   `json:"kind"`
	Path         string     `json:"path"`
	Bytes        int64      `json:"bytes"`
	Complete     bool       `json:"complete"`
	Error        string     `json:"error,omitempty"`
	FilesystemID string     `json:"filesystem_id,omitempty"`
	InUse        bool       `json:"in_use"`
	WorkspaceID  *uuid.UUID `json:"workspace_id,omitempty"`
	AgentRunID   *uuid.UUID `json:"agent_run_id,omitempty"`
	Label        string     `json:"label,omitempty"` // set by the server on read
}
type Snapshot struct {
	MeasuredAt  time.Time    `json:"measured_at"`
	ReceivedAt  time.Time    `json:"received_at"`
	Categories  []Category   `json:"categories"`
	Filesystems []Filesystem `json:"filesystems"`
	Items       []Item       `json:"items,omitempty"`
}
type Report struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	RuntimeID   uuid.UUID `json:"runtime_id"`
	DaemonID    string    `json:"daemon_id"`
	Snapshot    Snapshot  `json:"snapshot"`
}
type Machine struct {
	DaemonID   string    `json:"daemon_id"`
	Name       string    `json:"name"`
	Online     bool      `json:"online"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Snapshot   *Snapshot `json:"snapshot"`
	LowSpace   bool      `json:"low_space"` // any of its disks is nearly full
}
type Response struct {
	Machines []Machine `json:"machines"`
}

func (s Snapshot) Validate() error {
	bad := errors.New("invalid storage snapshot")
	if s.MeasuredAt.IsZero() || s.MeasuredAt.After(time.Now().Add(time.Minute)) || len(s.Categories) != 3 {
		return bad
	}
	seen := map[string]bool{}
	fsIDs := map[string]bool{}
	for _, f := range s.Filesystems {
		if f.ID == "" || len(f.ID) > 128 || fsIDs[f.ID] || f.AvailableBytes < 0 || len(f.Paths) == 0 || f.LowSpace || f.TotalBytes != nil && *f.TotalBytes < f.AvailableBytes {
			return bad
		}
		fsIDs[f.ID] = true
		for _, p := range f.Paths {
			if !validPath(p) {
				return bad
			}
		}
	}
	for _, c := range s.Categories {
		if (c.Key != "workspaces" && c.Key != "environments" && c.Key != "state") || seen[c.Key] || c.Bytes < 0 || len(c.Error) > 256 || c.Complete && c.Error != "" || !c.Complete && c.Error == "" {
			return bad
		}
		if c.Path != "" && !validPath(c.Path) {
			return bad
		}
		if c.Complete && c.Path == "" {
			return bad
		}
		if c.FilesystemID != "" && !fsIDs[c.FilesystemID] {
			return bad
		}
		seen[c.Key] = true
	}
	if len(s.Items) > MaxItems {
		return bad
	}
	keys := map[string]bool{}
	for _, it := range s.Items {
		if it.Key == "" || len(it.Key) > 4096 || keys[it.Key] || !validKind(it.Kind) || it.Bytes < 0 || !validPath(it.Path) || len(it.Error) > 256 || it.Complete == (it.Error != "") || it.Label != "" || it.FilesystemID != "" && !fsIDs[it.FilesystemID] {
			return bad
		}
		keys[it.Key] = true
	}
	return nil
}

func validKind(k ItemKind) bool {
	switch k {
	case KindStudy, KindAttempt, KindCache, KindBuilds, KindChats, KindEnvironment, KindState, KindOther:
		return true
	}
	return false
}

// LowSpace reports a nearly full disk: under 20 GiB free and, when the size
// is known, under 10% of it, so large disks don't warn with room to spare.
func LowSpace(available int64, total *int64) bool {
	const limit = 20 << 30
	return available < limit && (total == nil || available*10 < *total || *total == 0)
}
func validPath(p string) bool {
	return len(p) <= 4096 && filepath.IsAbs(p) && !strings.ContainsRune(p, 0)
}

// UnmarshalJSON requires measured counts explicitly, so a missing or null
// measurement cannot be accepted as a known zero.
func (c *Category) UnmarshalJSON(data []byte) error {
	type plain Category
	var value plain
	if err := decodeMeasurement(data, &value, "bytes", "complete"); err != nil {
		return err
	}
	*c = Category(value)
	return nil
}
func (it *Item) UnmarshalJSON(data []byte) error {
	type plain Item
	var value plain
	if err := decodeMeasurement(data, &value, "bytes", "complete"); err != nil {
		return err
	}
	*it = Item(value)
	return nil
}
func (f *Filesystem) UnmarshalJSON(data []byte) error {
	type plain Filesystem
	var value plain
	if err := decodeMeasurement(data, &value, "available_bytes"); err != nil {
		return err
	}
	*f = Filesystem(value)
	return nil
}
func decodeMeasurement(data []byte, out any, required ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, key := range required {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("explicit measurement required")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}
