package plugins

import (
	"bytes"
	"strings"
	"testing"
)

func smokeApp(slug, kind, url string) App {
	return App{Slug: slug, Name: slug, Connection: Connection{Kind: kind, URL: url}}
}

func TestSmokePassesAServerThatChallengesAndPublishesMetadata(t *testing.T) {
	v := newVendor(t)
	var out bytes.Buffer
	failed := Smoke(t.Context(), v.Client(), &out, []App{
		smokeApp("good-oauth", "oauth", v.URL+"/mcp"),
		smokeApp("good-key", "key", v.URL+"/mcp"),
		smokeApp("ignored", "local", ""),
	}, "")
	if len(failed) != 0 || !strings.Contains(out.String(), "ok   good-oauth") || !strings.Contains(out.String(), "ok   good-key: status 401") || strings.Contains(out.String(), "ignored") {
		t.Fatalf("failed %v\n%s", failed, out.String())
	}
}

func TestSmokeFailsAServerWithoutS256AndSkipsATenantAppWithoutOne(t *testing.T) {
	v := newVendor(t)
	v.s256 = false
	var out bytes.Buffer
	failed := Smoke(t.Context(), v.Client(), &out, []App{
		smokeApp("plain-pkce", "oauth", v.URL+"/mcp"),
		smokeApp("tenant", "oauth", "https://{tenant}.example.org/mcp"),
	}, "")
	if len(failed) != 1 || failed[0] != "plain-pkce" || !strings.Contains(out.String(), "skip tenant: needs a test tenant (set LYK_SMOKE_TENANT)") {
		t.Fatalf("failed %v\n%s", failed, out.String())
	}
}
