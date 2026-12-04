package sqllex

import (
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/dict"
)

// pgEnv — имена видны как X_<нормальная форма>: обычное — верхним регистром, иное — q:<точная форма>.
func pgEnv() *Env {
	d := dict.Postgres
	return &Env{Kept: d.Kept, IsKeyword: d.IsKeyword, IsHint: d.IsHint, BuiltinObject: d.IsBuiltinObject,
		Postgres: true, Name: func(norm string, quoted bool, pos Pos) string {
			if quoted != strings.HasPrefix(norm, "q:") {
				panic("quoted flag does not match the key " + norm)
			}
			return "X_" + norm
		}}
}

func TestPGCases(t *testing.T) {
	cases := []struct{ in, want string }{
		// параметры pg_stat_statements остаются, имена — нормальная форма
		{"select sum(qty) from shop.order_items where order_id = $1",
			"select sum(X_QTY) from X_SHOP.X_ORDER_ITEMS where X_ORDER_ID = $1"},
		// приведение типа — не bind; тип — ключевое слово
		{"select c.oid::regclass::text, x::int from pg_class c where relname = $2",
			"select a1.oid::regclass::text, X_X::int from pg_class a1 where X_RELNAME = $2"},
		// имена без кавычек сворачиваются, "orders" — то же имя, "Orders" — другое
		{`select * from Orders o join "orders" p on p.id = o.id join "Orders" q on q.id = o.id`,
			`select * from X_ORDERS a1 join X_ORDERS a2 on a2.X_ID = a1.X_ID join X_q:Orders a3 on a3.X_ID = a1.X_ID`},
		// строки: обычные, E'' с экранированием, в долларах; одинаковые значения — одна метка
		{`select 'a', E'it\'s', $$x'y$$, $tag$q$tag$, 'a'`, `select ?s1, ?s2, ?s3, ?s4, ?s1`},
		// числа с подчёркиванием и шестнадцатеричные, битовые строки
		{"select 1_000, 0x1F, 2.5e3, B'101', X'1F'", "select ?n1, ?n2, ?n3, ?x1, ?x2"},
		// вложенный комментарий удаляется целиком
		{"select /* a /* b */ c */ 1", "select   ?n1"},
		// интервал и дата
		{"select now() - interval '1 day', date '2026-01-01', timestamptz '2026-01-01 10:00'",
			"select now() - ?i1, ?d1, ?d2"},
		// встроенные схемы: имя после pg_catalog. и information_schema. остаётся
		{"select table_name from information_schema.tables where table_schema = 'shop'",
			"select X_TABLE_NAME from information_schema.tables where X_TABLE_SCHEMA = ?s1"},
		// имя с подчёркиванием в начале и с $; не-ASCII без кавычек — точная форма
		{"select _tmp, a$b from заказы", "select X__TMP, X_A$B from X_q:заказы"},
		// psql и 9.6: ? — нормализованная константа, остаётся
		{"select * from t where a = ? and b = ?", "select * from X_T where X_A = ? and X_B = ?"},
		// алиасы: LIMIT и OFFSET — не алиасы
		{"select * from shop.orders limit 10 offset 5", "select * from X_SHOP.X_ORDERS limit ?n1 offset ?n2"},
		// pg_hint_plan
		{"/*+ SeqScan(o) */ select * from orders o", "/*+ SeqScan(a1) */ select * from X_ORDERS a1"},
		// "" внутри имени в кавычках
		{`select "a""b" from t`, `select X_q:a"b from X_T`},
	}
	for _, c := range cases {
		if got := run(c.in, pgEnv()); got != c.want {
			t.Errorf("in   %s\ngot  %s\nwant %s", c.in, got, c.want)
		}
	}
}

// TestPGNothingSurvives — значения литералов не выходят ни в каком виде.
func TestPGNothingSurvives(t *testing.T) {
	in := `insert into t values ('secret1', E'secret\'2', $$secret3$$, $q$secret4$q$, U&'secret5', B'1100110011')`
	out := run(in, pgEnv())
	for _, w := range []string{"secret", "1100110011"} {
		if strings.Contains(out, w) {
			t.Fatalf("%q survived: %s", w, out)
		}
	}
}

// TestOracleUnchanged — диалект Oracle не видит синтаксиса PostgreSQL: :name — bind, $ — знак.
func TestOracleUnchanged(t *testing.T) {
	in := "select a from t where b = :x and c = 'v'"
	if got := run(in, readable()); got != "select X_A from X_T where X_B = :b1 and X_C = ?s1" {
		t.Fatal(got)
	}
}
