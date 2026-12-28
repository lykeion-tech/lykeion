package main

import (
	"testing"

	"lykeion/server/internal/testutil"
)

func TestServingPoolNeverCompilesQueries(t *testing.T) {
	env := testutil.Setup(t)
	pool, err := openPool(t.Context(), env.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var jit string
	if err := pool.QueryRow(t.Context(), "SHOW jit").Scan(&jit); err != nil || jit != "off" {
		t.Fatalf("jit = %q, %v; want off", jit, err)
	}
	if _, err := openPool(t.Context(), "postgres://%zz"); err == nil {
		t.Fatal("opened a pool from an invalid address")
	}
}
