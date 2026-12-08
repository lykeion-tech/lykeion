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
