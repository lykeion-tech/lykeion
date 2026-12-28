package handler

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A comment body carrying a NUL byte is the client's mistake: Postgres TEXT
// cannot store 0x00, so the request must be refused with 400, not fail as 500.
func TestCreateCommentRejectsNULByte(t *testing.T) {
	s := newServer(t)
	tok := s.signIn(t, "nul-comment@example.com")
	w := s.workspace(t, tok, "nul-comment")
	c := s.idleCard(t, tok, w.ID, "Does a NUL byte break comments?")

	var e struct {
		Error string `json:"error"`
	}
	code := s.call(t, "POST", "/api/cards/"+c.ID+"/comments", tok, w.ID, map[string]string{"body": "hello\x00world"}, &e)
	if code != 400 {
		t.Fatalf("NUL comment: got %d %q, want 400", code, e.Error)
	}
	if !strings.Contains(e.Error, "NUL") {
		t.Errorf("NUL comment error %q does not name NUL", e.Error)
	}
	var n int
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM comment WHERE card_id=$1`, c.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("NUL comment stored %d rows", n)
	}

	if code := s.call(t, "POST", "/api/cards/"+c.ID+"/comments", tok, w.ID, map[string]string{"body": "hello world"}, nil); code != 201 {
		t.Fatalf("plain comment: got %d, want 201", code)
	}
}

// Endpoints without their own NUL check reach fail with the Postgres error;
// fail must answer 400 for both the TEXT (22021) and jsonb (22P05) rejections.
func TestFailMapsUnstorableTextTo400(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"text NUL", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "22021"}), 400},
		{"jsonb NUL", &pgconn.PgError{Code: "22P05"}, 400},
		{"unique violation stays 500", &pgconn.PgError{Code: "23505"}, 500},
		{"missing row stays 404", pgx.ErrNoRows, 404},
		{"other error stays 500", errors.New("boom"), 500},
	} {
		rec := httptest.NewRecorder()
		fail(rec, httptest.NewRequest("POST", "/api/cards/x/comments", nil), tc.err)
		if rec.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
