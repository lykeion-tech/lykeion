package storageinfo

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestMeasurementsRequireExplicitIntegers(t *testing.T) {
	for _, raw := range []string{
		`{"key":"state","path":"/state","complete":true}`,
		`{"key":"state","path":"/state","bytes":null,"complete":true}`,
		`{"key":"state","path":"/state","bytes":1.2,"complete":true}`,
		`{"key":"state","path":"/state","bytes":0,"complete":null}`,
		`{"key":"state","path":"/state","bytes":0,"complete":true,"unknown":1}`,
	} {
		var c Category
		if json.Unmarshal([]byte(raw), &c) == nil {
			t.Fatalf("accepted malformed measurement %s", raw)
		}
	}
	var c Category
	if err := json.Unmarshal([]byte(`{"key":"state","path":"/state","bytes":0,"complete":true}`), &c); err != nil || c.Bytes != 0 || !c.Complete {
		t.Fatalf("explicit zero rejected: %+v %v", c, err)
	}
	for _, raw := range []string{`{"id":"1","available_bytes":null,"paths":["/state"]}`, `{"id":"1","paths":["/state"]}`} {
		var f Filesystem
		if json.Unmarshal([]byte(raw), &f) == nil {
			t.Fatalf("accepted unknown capacity %s", raw)
		}
	}
}

func validSnapshot() Snapshot {
	return Snapshot{
		MeasuredAt: time.Now().UTC(),
		Categories: []Category{
			{Key: "workspaces", Path: "/work", Bytes: 4, Complete: true, FilesystemID: "1"},
			{Key: "environments", Path: "/env", Complete: true, FilesystemID: "1"},
			{Key: "state", Path: "/state", Complete: false, Error: "unavailable"},
		},
		Filesystems: []Filesystem{{ID: "1", AvailableBytes: 100, Paths: []string{"/work", "/env"}}},
	}
}

func TestValidateAcceptsOldSnapshot(t *testing.T) {
	if err := validSnapshot().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateItems(t *testing.T) {
	ok := Item{Key: "workspaces/.caches", Kind: KindCache, Path: "/work/.caches", Bytes: 7, Complete: true, FilesystemID: "1"}
	s := validSnapshot()
	s.Items = []Item{ok}
	if err := s.Validate(); err != nil {
		t.Fatalf("valid item rejected: %v", err)
	}
	total := int64(1000)
	s.Filesystems[0].TotalBytes = &total
	if err := s.Validate(); err != nil {
		t.Fatalf("total rejected: %v", err)
	}
	many := make([]Item, 201)
	for i := range many {
		many[i] = ok
		many[i].Key = fmt.Sprint("k", i)
	}
	for name, mutate := range map[string]func(*Snapshot){
		"unknown kind":         func(s *Snapshot) { s.Items[0].Kind = "photos" },
		"negative bytes":       func(s *Snapshot) { s.Items[0].Bytes = -1 },
		"relative path":        func(s *Snapshot) { s.Items[0].Path = "work/.caches" },
		"unknown fs":           func(s *Snapshot) { s.Items[0].FilesystemID = "9" },
		"duplicate key":        func(s *Snapshot) { s.Items = append(s.Items, s.Items[0]) },
		"empty key":            func(s *Snapshot) { s.Items[0].Key = "" },
		"incomplete, no error": func(s *Snapshot) { s.Items[0].Complete = false },
		"label on input":       func(s *Snapshot) { s.Items[0].Label = "Download cache" },
		"low_space input":      func(s *Snapshot) { s.Filesystems[0].LowSpace = true },
		"total below free":     func(s *Snapshot) { small := int64(50); s.Filesystems[0].TotalBytes = &small },
		"over 200 items":       func(s *Snapshot) { s.Items = many },
	} {
		s := validSnapshot()
		s.Items = []Item{ok}
		mutate(&s)
		if s.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestItemRequiresExplicitMeasurement(t *testing.T) {
	for _, raw := range []string{
		`{"key":"a","kind":"cache","path":"/a","complete":true,"in_use":false}`,
		`{"key":"a","kind":"cache","path":"/a","bytes":1,"in_use":false}`,
		`{"key":"a","kind":"cache","path":"/a","bytes":null,"complete":true}`,
	} {
		var it Item
		if json.Unmarshal([]byte(raw), &it) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	var it Item
	if err := json.Unmarshal([]byte(`{"key":"a","kind":"cache","path":"/a","bytes":0,"complete":true,"in_use":false}`), &it); err != nil {
		t.Fatal(err)
	}
}

func TestLowSpace(t *testing.T) {
	const gib = int64(1) << 30
	const gb = int64(1_000_000_000)
	p := func(v int64) *int64 { return &v }
	for _, c := range []struct {
		available int64
		total     *int64
		want      bool
	}{
		{19 * gib, nil, true},
		{21 * gib, nil, false},
		{19 * gib, p(494 * gb), true},
		{41 * gb, p(494 * gb), false},
		{12 * gib, p(128 * gib), true},
		{13 * gib, p(128 * gib), false},
		{19 * gib, p(2 << 40), true},
		{0, p(0), true},
	} {
		if got := LowSpace(c.available, c.total); got != c.want {
			t.Errorf("LowSpace(%d, %v) = %v, want %v", c.available, c.total, got, c.want)
		}
	}
}
