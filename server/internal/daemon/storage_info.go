package daemon

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"lykeion/server/internal/storageinfo"
)

func measureStorage(ctx context.Context, cfg Config) storageinfo.Snapshot {
	out := storageinfo.Snapshot{MeasuredAt: time.Now().UTC(), Categories: []storageinfo.Category{{Key: "workspaces", Path: cfg.Home}, {Key: "environments", Path: cfg.EnvDir}, {Key: "state", Path: cfg.StateDir}}, Filesystems: []storageinfo.Filesystem{}}
	roots := make([]string, 3)
	canonical := make([]string, 3)
	for i, c := range out.Categories {
		if c.Path != "" {
			roots[i], _ = filepath.Abs(c.Path)
			// Resolve only configured roots, after rejecting a symlink at the
			// root itself. Parent aliases must share the same overlap identity.
			if info, err := os.Lstat(roots[i]); err == nil && info.IsDir() {
				canonical[i], _ = filepath.EvalSymlinks(roots[i])
			}
		}
	}
	filesystems := map[string]int{}
	for i := range out.Categories {
		c := &out.Categories[i]
		c.Path = roots[i]
		if ctx.Err() != nil {
			c.Error = "measurement cancelled"
			continue
		}
		if c.Path == "" {
			c.Error = "location not configured"
			continue
		}
		info, err := os.Lstat(c.Path)
		if err != nil || !info.IsDir() || canonical[i] == "" {
			c.Error = "location unavailable or not a directory"
			continue
		}
		root, err := os.OpenRoot(c.Path)
		if err != nil {
			c.Error = "location unreadable"
			continue
		}
		opened, statErr := root.Stat(".")
		if statErr != nil || !os.SameFile(info, opened) {
			root.Close()
			c.Error = "location changed during measurement"
			continue
		}
		c.Complete = true
		// Each file's size also goes to the item for its first path segment
		// (the whole folder, for state), so people can see what is big.
		items := map[string]int{}
		item := func(name string) *storageinfo.Item {
			top := strings.SplitN(name, "/", 2)[0]
			key := c.Key + "/" + top
			if c.Key == "state" {
				key, top = "state", ""
			}
			if j, ok := items[key]; ok {
				return &out.Items[j]
			}
			items[key] = len(out.Items)
			out.Items = append(out.Items, storageinfo.Item{Key: key, Kind: storageKind(c.Key, top), Path: filepath.Join(c.Path, filepath.FromSlash(top)), Complete: true, FilesystemID: c.FilesystemID})
			return &out.Items[len(out.Items)-1]
		}
		err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				c.Complete = false
				c.Error = "some entries could not be measured"
				if name != "." || c.Key == "state" {
					it := item(name)
					it.Complete, it.Error = false, c.Error
				}
				return nil
			}
			full := filepath.Join(c.Path, filepath.FromSlash(name))
			identity := filepath.Join(canonical[i], filepath.FromSlash(name))
			for j, other := range canonical {
				if j == i || other == "" {
					continue
				}
				if (other == canonical[i] && j < i) || (other != canonical[i] && insideStorage(canonical[i], other) && insideStorage(other, identity)) {
					if entry.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
			}
			stat, err := root.Lstat(name)
			if err != nil {
				c.Complete = false
				c.Error = "some entries could not be measured"
				return nil
			}
			if stat.Mode()&os.ModeSymlink != 0 {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if stat.IsDir() {
				id, available, total, err := storageFilesystem(root, name, stat)
				if err != nil {
					c.Complete = false
					c.Error = "filesystem capacity unavailable"
					return nil
				}
				if name == "." {
					c.FilesystemID = id
					if c.Key == "state" {
						item(name)
					}
				} else if !strings.Contains(name, "/") && c.Key != "state" {
					item(name).FilesystemID = id
				}
				if index, ok := filesystems[id]; ok {
					if name == "." {
						out.Filesystems[index].Paths = append(out.Filesystems[index].Paths, c.Path)
					}
				} else {
					filesystems[id] = len(out.Filesystems)
					out.Filesystems = append(out.Filesystems, storageinfo.Filesystem{ID: id, AvailableBytes: available, TotalBytes: &total, Paths: []string{full}})
				}
			} else if stat.Mode().IsRegular() {
				c.Bytes += stat.Size()
				item(name).Bytes += stat.Size()
			}
			return nil
		})
		root.Close()
		if err != nil {
			c.Complete = false
			c.Error = "measurement cancelled"
		}
	}
	return out
}

// storageKind classifies a direct child of a measured folder.
func storageKind(category, name string) storageinfo.ItemKind {
	switch category {
	case "state":
		return storageinfo.KindState
	case "environments":
		return storageinfo.KindEnvironment
	}
	switch {
	case validScopeScratch(name):
		return storageinfo.KindStudy
	case name == ".caches":
		return storageinfo.KindCache
	case name == "coresearch-builds":
		return storageinfo.KindBuilds
	case name == "coresearch":
		return storageinfo.KindChats
	}
	if _, ok := attemptRun(name); ok {
		return storageinfo.KindAttempt
	}
	return storageinfo.KindOther
}

// attemptRun reads the agent run from an attempt folder's name, "<run>-<n>".
func attemptRun(name string) (uuid.UUID, bool) {
	i := strings.LastIndexByte(name, '-')
	if i < 0 {
		return uuid.Nil, false
	}
	if _, err := strconv.Atoi(name[i+1:]); err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(name[:i])
	return id, err == nil
}

func insideStorage(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func (d *daemon) storageLoop(ctx context.Context) {
	// Reporting follows registration independently of heartbeats and claiming.
	measure := func() storageinfo.Snapshot {
		s := measureStorage(ctx, d.cfg)
		d.describeItems(&s)
		return s
	}
	snapshot := measure()
	sent := map[uuid.UUID]bool{}
	report := func() {
		for _, ref := range d.references() {
			if sent[ref.WorkspaceID] || ctx.Err() != nil {
				continue
			}
			in := storageinfo.Report{WorkspaceID: ref.WorkspaceID, RuntimeID: ref.RuntimeID, DaemonID: d.id, Snapshot: snapshot}
			if err := d.api.Do(ctx, "POST", "/api/daemon/storage", in, nil); err != nil {
				slog.Debug("storage report pending", "err", err)
				continue
			}
			sent[ref.WorkspaceID] = true
		}
	}
	report()
	refresh := time.NewTicker(10 * time.Minute)
	defer refresh.Stop()
	registration := time.NewTicker(15 * time.Second)
	defer registration.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh.C:
			snapshot = measure()
			sent = map[uuid.UUID]bool{}
			report()
		case <-registration.C:
			report()
		}
	}
}
