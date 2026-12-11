package middleware

import (
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestMobileRoutesAllowProjects(t *testing.T) {
	for _, c := range [][2]string{
		{"POST", "/api/researches"},
		{"PATCH", "/api/cards/c1/properties"},
		{"PATCH", "/api/coresearch/conversations/c1"},
		{"DELETE", "/api/coresearch/conversations/c1"},
	} {
		if !mobileRoutes.Match(chi.NewRouteContext(), c[0], c[1]) {
			t.Errorf("%s %s denied on mobile", c[0], c[1])
		}
	}
	if mobileRoutes.Match(chi.NewRouteContext(), "DELETE", "/api/researches/r1") {
		t.Error("deleting a project must stay off mobile")
	}
}

func TestMobileRoutesAllowStudyFollowUpsAndUploads(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/cards/c1", true},
		{"POST", "/api/cards/c1/reopen", true},
		{"POST", "/api/cards/c1/redo", true},
		{"POST", "/api/coresearch/uploads", true},
		{"GET", "/api/cards", false},
		{"POST", "/api/cards", false},
		{"PATCH", "/api/cards/c1", false},
		{"DELETE", "/api/cards/c1", false},
		{"POST", "/api/cards/c1/stop", false},
		{"POST", "/api/attachments", false},
		{"POST", "/api/coresearch/projects/p1/files", false},
	} {
		if got := mobileRoutes.Match(chi.NewRouteContext(), c.method, c.path); got != c.want {
			t.Errorf("%s %s on mobile: %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
