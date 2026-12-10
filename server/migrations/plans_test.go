package migrations_test

import (
	"io/fs"
	"testing"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestPlansRollBackAndApplyAgain(t *testing.T) {
	env := testutil.Setup(t)
	for _, name := range []string{"0105_stripe.down.sql", "0104_read_only_sweeps.down.sql", "0103_plans.down.sql", "0103_plans.up.sql", "0104_read_only_sweeps.up.sql", "0105_stripe.up.sql"} {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.Owner.Exec(t.Context(), string(b)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
