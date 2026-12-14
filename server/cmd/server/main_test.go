package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/auth"
	"lykeion/server/internal/billing"
	"lykeion/server/internal/migrate"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

// TestMain serves pack checks when the test binary is started as a check child.
func TestMain(m *testing.M) {
	os.Exit(m.Run())
}

func config(t *testing.T, env *testutil.Env) map[string]string {
	t.Helper()
	return map[string]string{"DATABASE_URL": env.AppURL, "MIGRATE_DATABASE_URL": env.OwnerURL, "REDIS_URL": env.RedisURL, "JWT_SECRET": "0123456789abcdef0123456789abcdef", "LISTEN_ADDR": "127.0.0.1:0", "COOKIE_SECURE": "false", "STORAGE": "local:" + t.TempDir()}
}

func TestStorageSetting(t *testing.T) {
	if _, err := newStorage(context.Background(), func(k string) string { return map[string]string{"STORAGE": "local:" + t.TempDir()}[k] }); err != nil {
		t.Fatal(err)
	}
	if _, err := newStorage(context.Background(), func(string) string { return "" }); err == nil {
		t.Fatal("no STORAGE setting was accepted")
	}
	for _, setting := range []string{"local:", "local:relative", "local:" + filepath.Join(t.TempDir(), "file"), "unknown"} {
		if strings.HasSuffix(setting, "file") {
			if err := os.WriteFile(strings.TrimPrefix(setting, "local:"), []byte("not a directory"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := newStorage(context.Background(), func(k string) string {
			if k == "STORAGE" {
				return setting
			}
			return ""
		}); err == nil {
			t.Fatalf("invalid STORAGE accepted: %q", setting)
		}
	}
	for _, values := range []map[string]string{
		{"STORAGE": "s3"},
		{"STORAGE": "s3", "S3_BUCKET": "bucket"},
		{"STORAGE": "s3", "S3_BUCKET": "bucket", "S3_REGION": "us-east-1", "S3_ENDPOINT": "not-a-url"},
	} {
		if _, err := newStorage(context.Background(), func(k string) string { return values[k] }); err == nil {
			t.Fatalf("invalid S3 configuration accepted: %+v", values)
		}
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test-only-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-only-secret")
	validS3 := map[string]string{"STORAGE": "s3", "S3_BUCKET": "test-bucket", "S3_REGION": "us-east-1", "S3_ENDPOINT": "http://127.0.0.1:9000"}
	blobs, err := newStorage(context.Background(), func(k string) string { return validS3[k] })
	if err != nil {
		t.Fatalf("valid S3 settings: %v", err)
	}
	if _, ok := blobs.(*storage.S3); !ok {
		t.Fatalf("STORAGE=s3 selected %T", blobs)
	}
}

func TestServerRejectsMissingStorageBeforeReady(t *testing.T) {
	env := testutil.Setup(t)
	values := config(t, env)
	delete(values, "STORAGE")
	ready := make(chan string, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := run(ctx, func(k string) string { return values[k] }, ready); err == nil || !strings.Contains(err.Error(), "STORAGE") {
		t.Fatalf("missing storage was accepted: %v", err)
	}
	select {
	case addr := <-ready:
		t.Fatalf("announced ready without storage: %s", addr)
	default:
	}
}
func start(t *testing.T, values map[string]string) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, func(k string) string { return values[k] }, ready) }()
	select {
	case addr := <-ready:
		return addr, cancel, done
	case err := <-done:
		t.Fatalf("startup: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("startup timed out")
	}
	return "", cancel, done
}
func stopped(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown stalled")
	}
}
func TestServerStartsMigratedAndReady(t *testing.T) {
	env := testutil.Setup(t)
	if _, err := env.Owner.Exec(context.Background(), "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	addr, cancel, done := start(t, config(t, env))
	resp, err := http.Get("http://" + addr + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("readyz: %d", resp.StatusCode)
	}
	var count int
	if err := env.Owner.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&count); err != nil || count == 0 {
		t.Fatalf("migrations: %d %v", count, err)
	}
	cancel()
	stopped(t, done)
}
func TestServerRefusesWeakSecret(t *testing.T) {
	err := run(context.Background(), func(k string) string {
		if k == "JWT_SECRET" {
			return "short"
		}
		return ""
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("weak secret: %v", err)
	}
}

func TestServerRefusesHalfAReviewLogin(t *testing.T) {
	for _, c := range []struct{ email, code, want string }{
		{"review@lab.test", "", "REVIEW_LOGIN_CODE"},
		{"", "123456", "REVIEW_LOGIN_EMAIL"},
		{"review@lab.test", "12345", "REVIEW_LOGIN_CODE must be 6 digits"},
		{"review@lab.test", "12345a", "REVIEW_LOGIN_CODE must be 6 digits"},
		{"review", "123456", "REVIEW_LOGIN_EMAIL"},
	} {
		err := run(context.Background(), func(k string) string {
			return map[string]string{"JWT_SECRET": "0123456789abcdef0123456789abcdef", "REVIEW_LOGIN_EMAIL": c.email, "REVIEW_LOGIN_CODE": c.code}[k]
		}, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) || (c.code != "" && strings.Contains(err.Error(), c.code)) {
			t.Errorf("%q %q: %v", c.email, c.code, err)
		}
	}
	if email, code, err := reviewLogin(func(k string) string {
		return map[string]string{"REVIEW_LOGIN_EMAIL": " Review@Lab.test ", "REVIEW_LOGIN_CODE": "012345"}[k]
	}); err != nil || email != "review@lab.test" || code != "012345" {
		t.Errorf("good: %q %q %v", email, code, err)
	}
}

func TestSignInWithAppleSettings(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	p8 := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	full := map[string]string{"APPLE_SIGNIN_KEY": p8, "APPLE_SIGNIN_KEY_ID": "KEY1234567", "APPLE_TEAM_ID": "TEAM123456", "LYK_SECRET_KEY": "x"}
	if a, err := signInWithApple(func(k string) string { return full[k] }); err != nil || a == nil || a.TeamID != "TEAM123456" {
		t.Errorf("all set: %v %v", a, err)
	}
	if a, err := signInWithApple(func(string) string { return "" }); err != nil || a != nil {
		t.Errorf("none set: %v %v", a, err)
	}
	for drop, want := range map[string]string{"APPLE_TEAM_ID": "APPLE_TEAM_ID", "LYK_SECRET_KEY": "LYK_SECRET_KEY"} {
		if _, err := signInWithApple(func(k string) string {
			if k == drop {
				return ""
			}
			return full[k]
		}); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), p8) {
			t.Errorf("without %s: %v", drop, err)
		}
	}
}

func TestExternalMigrationsServeWithoutOwnerCredential(t *testing.T) {
	env := testutil.Setup(t)
	values := config(t, env)
	values["MIGRATIONS_MODE"] = "external"
	delete(values, "MIGRATE_DATABASE_URL")
	_, cancel, done := start(t, values)
	cancel()
	stopped(t, done)
	if _, err := env.App.Exec(t.Context(), `SELECT * FROM public.schema_migrations`); err == nil {
		t.Fatal("app role can read migration ledger")
	}
	if _, err := env.App.Exec(t.Context(), `DELETE FROM public.schema_migrations`); err == nil {
		t.Fatal("app role can write migration ledger")
	}
}

func TestExternalMigrationCheckerRejectsInvalidVersionSets(t *testing.T) {
	env := testutil.Setup(t)
	versions, err := migrate.Versions(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{
		`array_append($1::integer[], NULL::integer)`,
		`array_append($1::integer[], ($1::integer[])[1])`,
		`array_append($1::integer[], 0)`,
		`($1::integer[])[1:0]`,
	} {
		var ok bool
		if err := env.App.QueryRow(t.Context(), `SELECT public.lykeion_schema_compatible(`+expr+`)`, versions).Scan(&ok); err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if ok {
			t.Fatalf("invalid version set accepted: %s", expr)
		}
	}
}

func TestExternalMigrationCheckerAfterConcurrentCommit(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	versions, err := migrate.Versions(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	readCommitted, err := env.App.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer readCommitted.Rollback(context.Background())
	repeatable, err := env.App.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer repeatable.Rollback(context.Background())
	for _, tx := range []pgx.Tx{readCommitted, repeatable} {
		var one int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM public."user"`).Scan(&one); err != nil {
			t.Fatal(err)
		}
	}
	writer, err := env.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if _, err := writer.Exec(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `INSERT INTO public.schema_migrations(version) VALUES (999999)`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var locked bool
	if err := readCommitted.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock_shared($1::bigint)`, migrate.LockKey).Scan(&locked); err != nil || !locked {
		t.Fatalf("shared lock: %v %v", locked, err)
	}
	for _, tx := range []pgx.Tx{readCommitted, repeatable} {
		var compatible bool
		if err := tx.QueryRow(ctx, `SELECT public.lykeion_schema_compatible($1::integer[])`, versions).Scan(&compatible); err != nil {
			t.Fatal(err)
		}
		if compatible {
			t.Fatal("stale schema accepted")
		}
	}
}

func TestExternalMigrationsRejectIncompleteSchema(t *testing.T) {
	env := testutil.Setup(t)
	if _, err := env.Owner.Exec(t.Context(), `DELETE FROM public.schema_migrations WHERE version=1`); err != nil {
		t.Fatal(err)
	}
	values := config(t, env)
	values["MIGRATIONS_MODE"] = "external"
	values["MIGRATE_DATABASE_URL"] = "not a database URL"
	ready := make(chan string, 1)
	err := run(t.Context(), func(k string) string { return values[k] }, ready)
	if err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("incomplete schema: %v", err)
	}
	select {
	case addr := <-ready:
		t.Fatalf("announced ready: %s", addr)
	default:
	}
}

func TestExternalMigrationsFailClosedBeforeReady(t *testing.T) {
	for _, scenario := range []string{"missing checker", "migration lock", "unsafe role"} {
		t.Run(scenario, func(t *testing.T) {
			env := testutil.Setup(t)
			values := config(t, env)
			values["MIGRATIONS_MODE"] = "external"
			delete(values, "MIGRATE_DATABASE_URL")
			switch scenario {
			case "missing checker":
				if _, err := env.Owner.Exec(t.Context(), `DROP FUNCTION public.lykeion_schema_compatible(integer[])`); err != nil {
					t.Fatal(err)
				}
			case "migration lock":
				conn, err := env.Owner.Acquire(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Release()
				if _, err := conn.Exec(t.Context(), `SELECT pg_advisory_lock(724501::bigint)`); err != nil {
					t.Fatal(err)
				}
				defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(724501::bigint)`)
			case "unsafe role":
				values["DATABASE_URL"] = env.OwnerURL
			}
			ready := make(chan string, 1)
			err := run(t.Context(), func(k string) string { return values[k] }, ready)
			if err == nil {
				t.Fatal("unsafe startup succeeded")
			}
			select {
			case addr := <-ready:
				t.Fatalf("announced ready: %s", addr)
			default:
			}
		})
	}
}

func TestExternalMigrationsRejectFutureVersions(t *testing.T) {
	env := testutil.Setup(t)
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO public.schema_migrations(version) VALUES (999999)`); err != nil {
		t.Fatal(err)
	}
	values := config(t, env)
	values["MIGRATIONS_MODE"] = "external"
	values["MIGRATE_DATABASE_URL"] = "not a database URL"
	ready := make(chan string, 1)
	err := run(t.Context(), func(k string) string { return values[k] }, ready)
	if err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("newer schema: %v", err)
	}
	select {
	case addr := <-ready:
		t.Fatalf("announced ready: %s", addr)
	default:
	}
}

func TestServerRejectsUnknownMigrationMode(t *testing.T) {
	values := map[string]string{"JWT_SECRET": "0123456789abcdef0123456789abcdef", "MIGRATIONS_MODE": "externl"}
	if err := run(t.Context(), func(k string) string { return values[k] }, nil); err == nil || !strings.Contains(err.Error(), "MIGRATIONS_MODE") {
		t.Fatalf("unknown mode: %v", err)
	}
}

func TestServerRejectsInvalidConfiguration(t *testing.T) {
	for _, key := range []string{"JWT_SECRET", "DATABASE_URL", "MIGRATE_DATABASE_URL", "REDIS_URL"} {
		t.Run(key, func(t *testing.T) {
			values := map[string]string{"JWT_SECRET": "0123456789abcdef0123456789abcdef", "DATABASE_URL": "x", "MIGRATE_DATABASE_URL": "x", "REDIS_URL": "x"}
			delete(values, key)
			if err := run(context.Background(), func(k string) string { return values[k] }, nil); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("missing %s: %v", key, err)
			}
		})
	}
}

func TestStartupNamesMissingSettings(t *testing.T) {
	all := map[string]string{"JWT_SECRET": "0123456789abcdef0123456789abcdef", "PUBLIC_URL": "https://lab.test", "STRIPE_SECRET_KEY": "sk_test_never_log_this", "STRIPE_WEBHOOK_SECRET": "whsec_x",
		"STRIPE_PRICE_GROUP_MONTH": "p1", "STRIPE_PRICE_GROUP_YEAR": "p2", "STRIPE_PRICE_LAB_MONTH": "p3", "STRIPE_PRICE_LAB_YEAR": "p4"}
	start := func(change func(map[string]string)) string {
		values := maps.Clone(all)
		change(values)
		err := run(t.Context(), func(k string) string { return values[k] }, nil)
		if err == nil {
			t.Fatal("started")
		}
		if strings.Contains(err.Error(), "never_log_this") {
			t.Error("the key is in the error")
		}
		return err.Error()
	}
	for key := range all {
		if key == "JWT_SECRET" || key == "STRIPE_SECRET_KEY" {
			continue
		}
		if got := start(func(v map[string]string) { delete(v, key) }); !strings.Contains(got, key) {
			t.Errorf("without %s: %s", key, got)
		}
	}
	if got := start(func(v map[string]string) { delete(v, "STRIPE_PRICE_LAB_YEAR"); delete(v, "STRIPE_WEBHOOK_SECRET") }); !strings.Contains(got, "STRIPE_PRICE_LAB_YEAR") || !strings.Contains(got, "STRIPE_WEBHOOK_SECRET") {
		t.Errorf("two missing: %s", got)
	}
	if got := start(func(v map[string]string) { v["STRIPE_PRICE_LAB_YEAR"] = "p1" }); !strings.Contains(got, "STRIPE_PRICE_") {
		t.Errorf("one price twice: %s", got)
	}
	for _, limit := range []string{"0", "-1", "many", "3000000000"} {
		if got := start(func(v map[string]string) { v["JEV_MONTHLY_LIMIT"] = limit }); !strings.Contains(got, "JEV_MONTHLY_LIMIT") {
			t.Errorf("limit %s: %s", limit, got)
		}
	}
	for _, change := range []func(map[string]string){func(map[string]string) {}, func(v map[string]string) { clear(v); v["JWT_SECRET"] = all["JWT_SECRET"] }} {
		if got := start(change); strings.Contains(got, "STRIPE") {
			t.Errorf("refused a complete or absent setup: %s", got)
		}
	}
}

func TestServerRejectsUnsafeDatabaseRoles(t *testing.T) {
	env := testutil.Setup(t)
	for _, mode := range []string{"owner", "wrong-role", "superuser", "bypassrls", "table-owner"} {
		t.Run(mode, func(t *testing.T) {
			values := config(t, env)
			switch mode {
			case "owner":
				values["DATABASE_URL"] = env.OwnerURL
			case "wrong-role":
				if _, err := env.Owner.Exec(context.Background(), "CREATE ROLE unsafeapp LOGIN PASSWORD 'unsafe'"); err != nil {
					t.Fatal(err)
				}
				defer env.Owner.Exec(context.Background(), "DROP ROLE unsafeapp")
				u, _ := url.Parse(env.AppURL)
				u.User = url.UserPassword("unsafeapp", "unsafe")
				values["DATABASE_URL"] = u.String()
			case "superuser":
				if _, err := env.Owner.Exec(context.Background(), "ALTER ROLE lykeion_app SUPERUSER"); err != nil {
					t.Fatal(err)
				}
				defer env.Owner.Exec(context.Background(), "ALTER ROLE lykeion_app NOSUPERUSER")
			case "bypassrls":
				if _, err := env.Owner.Exec(context.Background(), "ALTER ROLE lykeion_app BYPASSRLS"); err != nil {
					t.Fatal(err)
				}
				defer env.Owner.Exec(context.Background(), "ALTER ROLE lykeion_app NOBYPASSRLS")
			case "table-owner":
				if _, err := env.Owner.Exec(context.Background(), "ALTER TABLE card OWNER TO lykeion_app"); err != nil {
					t.Fatal(err)
				}
				defer env.Owner.Exec(context.Background(), "ALTER TABLE card OWNER TO owner")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ready := make(chan string, 1)
			err := run(ctx, func(k string) string { return values[k] }, ready)
			if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
				t.Fatalf("unsafe role accepted or wrong error: %v", err)
			}
			select {
			case addr := <-ready:
				t.Fatalf("unsafe startup announced ready: %s", addr)
			default:
			}
		})
	}
}
func TestServerRejectsUnavailableDependenciesBeforeReady(t *testing.T) {
	env := testutil.Setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	for _, key := range []string{"DATABASE_URL", "REDIS_URL"} {
		t.Run(key, func(t *testing.T) {
			values := config(t, env)
			u, _ := url.Parse(values[key])
			u.Host = addr
			values[key] = u.String()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			ready := make(chan string, 1)
			if err := run(ctx, func(k string) string { return values[k] }, ready); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("unavailable %s: %v", key, err)
			}
			select {
			case addr := <-ready:
				t.Fatalf("announced ready: %s", addr)
			default:
			}
		})
	}
}
func TestServerCancellationClosesWebSocket(t *testing.T) {
	env := testutil.Setup(t)
	values := config(t, env)
	id := uuid.New()
	if _, err := env.Owner.Exec(context.Background(), `INSERT INTO "user" (id,email,name) VALUES ($1,'socket@example.org','socket')`, id); err != nil {
		t.Fatal(err)
	}
	tok, err := (auth.Issuer{Secret: []byte(values["JWT_SECRET"]), TTL: time.Hour}).Issue(id, "socket@example.org")
	if err != nil {
		t.Fatal(err)
	}
	addr, cancel, done := start(t, values)
	req, err := http.NewRequest("POST", "http://"+addr+"/api/workspaces", strings.NewReader(`{"slug":"socket-lab","name":"Socket lab"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ws struct{ ID string }
	err = json.NewDecoder(resp.Body).Decode(&ws)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("workspace: %d %v", resp.StatusCode, err)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/ws", http.Header{"Authorization": {"Bearer " + tok}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(map[string]any{"type": "subscribe", "workspace": ws.ID, "cursor": 0}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var message struct {
		Type  string
		Event struct{ Type string }
	}
	// Creating a workspace installs its laboratory before announcing the workspace.
	for message.Event.Type != "workspace.created" {
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatalf("active subscription: %+v %v", message, err)
		}
	}
	cancel()
	stopped(t, done)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("socket remained open")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("socket not closed on shutdown")
	}
}
func TestServerReadyDeliveryIsBounded(t *testing.T) {
	env := testutil.Setup(t)
	values := config(t, env)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, func(k string) string { return values[k] }, make(chan string)) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "ready") {
			t.Fatalf("ready timeout: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unread ready channel stalled startup")
	}
}

func TestServerCancellationDuringSMTPReleasesPoolAndRollsBack(t *testing.T) {
	env := testutil.Setup(t)
	values := config(t, env)
	user, ws := uuid.New(), uuid.New()
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO "user" (id,email,name) VALUES ($1,'owner@lab.org','owner')`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO workspace (id,slug,name) VALUES ($1,'shutdown-mail','mail')`, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO member (workspace_id,user_id,role) VALUES ($1,$2,'owner')`, ws, user); err != nil {
		t.Fatal(err)
	}
	token, err := (auth.Issuer{Secret: []byte(values["JWT_SECRET"]), TTL: time.Hour}).Issue(user, "owner@lab.org")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	values["SMTP_ADDR"], values["SMTP_FROM"] = ln.Addr().String(), "owner@lab.org"
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	addr, cancel, done := start(t, values)
	req, err := http.NewRequest("POST", "http://"+addr+"/api/workspaces/"+ws.String()+"/invitations", strings.NewReader(`{"email":"guest@lab.org","role":"member"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		response <- err
	}()
	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-time.After(time.Second):
		t.Fatal("SMTP not connected")
	}
	defer conn.Close()
	cancel()
	stopped(t, done)
	select {
	case <-response:
	case <-time.After(time.Second):
		t.Fatal("HTTP request retained")
	}
	// Server start installs the laboratory in every workspace and records that event.
	for table, query := range map[string]string{
		"workspace_invitation": "SELECT count(*) FROM workspace_invitation WHERE workspace_id=$1",
		"event":                "SELECT count(*) FROM event WHERE workspace_id=$1 AND type <> 'laboratory.installed'",
	} {
		var n int
		if err := env.Owner.QueryRow(t.Context(), query, ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s committed during SMTP cancellation: %d", table, n)
		}
	}
}

func TestAppleSettings(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	good := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	all := map[string]string{"APPLE_IAP_KEY": good, "APPLE_IAP_KEY_ID": "KEYID12345", "APPLE_IAP_ISSUER_ID": "issuer", "STRIPE_SECRET_KEY": "sk_test_x"}
	read := func(change func(map[string]string)) (*billing.Apple, error) {
		values := maps.Clone(all)
		change(values)
		return appleIAP(func(k string) string { return values[k] })
	}
	if a, err := read(func(v map[string]string) { clear(v) }); a != nil || err != nil {
		t.Errorf("none: %v %v", a, err)
	}
	if a, err := read(func(map[string]string) {}); err != nil || a == nil || a.Key == nil || a.KeyID != "KEYID12345" || a.IssuerID != "issuer" {
		t.Errorf("all: %+v %v", a, err)
	}
	names := []string{"APPLE_IAP_KEY", "APPLE_IAP_KEY_ID", "APPLE_IAP_ISSUER_ID"}
	for i, name := range names {
		_, err := read(func(v map[string]string) { delete(v, name) })
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: %v", name, err)
		}
		other := names[(i+1)%3]
		_, err = read(func(v map[string]string) { delete(v, name); delete(v, other) })
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), other) {
			t.Errorf("without %s and %s: %v", name, other, err)
		}
	}
	if _, err := read(func(v map[string]string) { delete(v, "STRIPE_SECRET_KEY") }); err == nil || !strings.Contains(err.Error(), "STRIPE_SECRET_KEY") {
		t.Errorf("without Stripe: %v", err)
	}
	for _, bad := range []string{"not-a-key-never-log-this", base64.StdEncoding.EncodeToString([]byte("never log this"))} {
		_, err := read(func(v map[string]string) { v["APPLE_IAP_KEY"] = bad })
		if err == nil || strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), "never") {
			t.Errorf("bad key: %v", err)
		}
	}
}
