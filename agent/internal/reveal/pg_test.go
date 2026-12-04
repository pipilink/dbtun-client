package reveal

import (
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Карточка PostgreSQL (backend/dbtun/cards/postgres.py): имена в "…" и в '…' раскрываются точной формой
// forms.postgres (нижний регистр), строки \echo — только показ, база — для команды psql.
func TestRevealPostgresCard(t *testing.T) {
	k := testKey(t)
	m := namemap.New()
	pg := pseud.NewDialect(k.Pseud(), m, "2026-11-24", pseud.Postgres)
	db := pg.Name(pseud.NSName, pseud.KindDB, pseud.PGNorm("app"))
	sch := pg.Name(pseud.NSName, pseud.KindSchema, pseud.PGNorm("shop"))
	tbl := pg.Name(pseud.NSName, pseud.KindTable, pseud.PGNorm("order_items"))
	col := pg.Name(pseud.NSName, pseud.KindColumn, pseud.PGNorm("order_id"))
	sysid := pg.Name(pseud.NSDBID, pseud.KindDB, "7711371875752300584")
	apply := "-- Target: PostgreSQL 16.4, database " + db + ", system identifier " + sysid + "\n" +
		"\\echo === index on " + sch + "." + tbl + " ===\n" +
		"DO $dbtun$\nBEGIN\n" +
		"  IF current_database() <> '" + db + "' THEN\n" +
		"    RAISE EXCEPTION 'STOP 20002: the card is for database " + db + " - stop';\n  END IF;\n" +
		"  IF (SELECT system_identifier::text FROM pg_control_system()) <> '" + sysid + "' THEN\n" +
		"    RAISE EXCEPTION 'STOP 20010';\n  END IF;\nEND\n$dbtun$;\n" +
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS \"dbtun_ix_0c9369c7\" ON \"" + sch + "\".\"" + tbl + "\" (\"" + col +
		"\");\n"
	rollback := "DROP INDEX CONCURRENTLY IF EXISTS \"" + sch + "\".\"dbtun_ix_0c9369c7\";\n"
	priv, s := testSigner()
	c := &Card{Format: Format, Card: "dcb8313aa9", Template: "pg_index_create", Title: "индекс " + tbl}
	c.Client.KeyID, c.Client.Region = k.ID(), k.Region
	c.Target.DBMS, c.Target.DBID, c.Target.Database, c.Target.Version = "postgres", sysid, db, "16.4"
	c.Scripts = Scripts{Apply: apply, Rollback: rollback}
	c.SHA256 = ScriptHash(apply, rollback)
	c.Approved = &Approval{SHA256: c.SHA256, ApprovedAt: "2026-11-24T00:00:00+00:00", By: "web"}
	got, signer, err := Open(signed(t, priv, s, c), []Signer{s})
	if err != nil {
		t.Fatal(err)
	}
	res, err := RevealCard(got, signer, k, m, "")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(db, "app", sch, "shop", tbl, "order_items", col, "order_id",
		sysid, "7711371875752300584").Replace(apply)
	if res.Files["apply"] != want {
		t.Errorf("apply:\n%s\nwant:\n%s", res.Files["apply"], want)
	}
	if res.Database != "app" || res.Title != "индекс order_items" || !strings.Contains(res.Report(), "PostgreSQL 16.4") {
		t.Errorf("database %q, title %q", res.Database, res.Title)
	}

	// то же имя в Oracle-карточке раскрылось бы формой Oracle — её у записи нет: отказ
	if _, err := RevealCard(func() *Card { x := *got; x.Target.DBMS = "oracle"; return &x }(), signer, k, m, ""); err == nil ||
		!strings.Contains(err.Error(), "no Oracle form") {
		t.Errorf("oracle card with postgres-only names: %v", err)
	}

	// имя вне кавычек в коде: PostgreSQL свернул бы регистр — только для обычного имени в нижнем регистре
	mixed := pg.Name(pseud.NSName, pseud.KindTable, pseud.PGNorm("Orders"))
	r := NewFor(k, m, "postgres")
	r.Reveal("apply.sql", "VACUUM "+mixed+";\n", Script)
	if err := r.Err(); err == nil || !strings.Contains(err.Error(), "PostgreSQL would change its case") {
		t.Errorf("mixed case outside quotes: %v", err)
	}
	r = NewFor(k, m, "postgres")
	if out := r.Reveal("apply.sql", "VACUUM \""+mixed+"\";\nVACUUM "+tbl+";\n", Script); r.Err() != nil ||
		out != "VACUUM \"Orders\";\nVACUUM order_items;\n" {
		t.Errorf("%q %v", out, r.Err())
	}
}
