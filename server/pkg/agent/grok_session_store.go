package agent

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Saved Grok sessions are kept for a month after their last save or resume.
// Each store (the machine owner's, or one guest's) also keeps at most this
// many sessions and bytes, removing the least recently used first.
const (
	grokSessionMaxAge          = 30 * 24 * time.Hour
	grokMaxSavedSessions       = 100
	grokMaxStoredBytes   int64 = 1 << 30
)

var (
	grokStoreMu      sync.Mutex
	grokSavedSession = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

type grokRetention struct {
	maxAge   time.Duration
	maxCount int
	maxBytes int64
}

func saveGrokSession(home, store, id string) error {
	return saveGrokSessionLimited(home, store, id, grokMaxSessionBytes)
}

func saveGrokSessionLimited(home, store, id string, limit int64) error {
	grokStoreMu.Lock()
	defer grokStoreMu.Unlock()
	err := saveSession(home, store, id, func(src *os.Root, to string) error {
		if err := copyGrokSessionsLimited(src, to, &grokSessionBudget{limit: limit}); err != nil {
			return err
		}
		now := time.Now()
		return os.Chtimes(to, now, now)
	})
	if store != "" && id != "" {
		current := ""
		if err == nil {
			current = filepath.Base(sessionDir(store, id))
		}
		limits := grokRetention{maxAge: grokSessionMaxAge, maxCount: grokMaxSavedSessions, maxBytes: grokMaxStoredBytes}
		if e := pruneGrokSessions(store, current, time.Now(), limits); e != nil {
			slog.Warn("prune Grok sessions", "path", store, "err", e)
		}
	}
	return err
}

func restoreGrokSession(store, id, home string) error {
	grokStoreMu.Lock()
	defer grokStoreMu.Unlock()
	if err := restoreSession(store, id, home, copyGrokSessions); err != nil {
		return err
	}
	if store != "" && id != "" {
		now := time.Now()
		if err := os.Chtimes(sessionDir(store, id), now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("mark Grok session used", "err", err)
		}
	}
	return nil
}

type savedGrokSession struct {
	name string
	used time.Time
	size int64
}

// pruneGrokSessions removes only saved session folders. Temporary saves of
// other runs and anything else in the store are left alone, except temporary
// saves older than the retention period, left by a daemon that stopped.
func pruneGrokSessions(store, current string, now time.Time, limits grokRetention) error {
	root, err := openRealDir(store)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var result error
	remove := func(name string) {
		if err := root.RemoveAll(name); err != nil {
			result = errors.Join(result, err)
		}
	}
	var saved []savedGrokSession
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() {
			continue
		}
		temporary := len(name) > len(".save-") && strings.HasPrefix(name, ".save-")
		if !temporary && !grokSavedSession.MatchString(name) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		keep := current == name
		if !keep && now.Sub(fi.ModTime()) > limits.maxAge {
			remove(name)
			continue
		}
		if temporary {
			continue
		}
		var size int64
		err = fs.WalkDir(root.FS(), name, func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				size += info.Size()
			}
			return nil
		})
		if err != nil {
			result = errors.Join(result, err)
		}
		used := fi.ModTime()
		saved = append(saved, savedGrokSession{name: name, used: used, size: size})
	}
	slices.SortFunc(saved, func(a, b savedGrokSession) int {
		if (a.name == current) != (b.name == current) {
			if a.name == current {
				return -1
			}
			return 1
		}
		if c := b.used.Compare(a.used); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	count := 0
	var total int64
	for _, s := range saved {
		if s.name != current && (count+1 > limits.maxCount || total+s.size > limits.maxBytes) {
			remove(s.name)
			continue
		}
		count++
		total += s.size
	}
	return result
}
