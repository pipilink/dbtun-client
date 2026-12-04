package sqllex

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/dict"
)

// readable — имена видны в выходе как X_<имя>: удобно сверять структуру.
func readable() *Env {
	return &Env{Kept: dict.Kept, IsKeyword: dict.IsKeyword, IsHint: dict.IsHint, BuiltinObject: dict.IsBuiltinObject,
		Name: func(norm string, quoted bool, pos Pos) string {
			if quoted {
				return "Q_" + norm
			}
			return "X_" + norm
		}}
}

// opaque — имена заменяются хешем: исходник в выходе не встречается.
func opaque() *Env {
	return &Env{Kept: dict.Kept, IsKeyword: dict.IsKeyword, IsHint: dict.IsHint, BuiltinObject: dict.IsBuiltinObject,
		Name: func(norm string, quoted bool, pos Pos) string {
			h := fnv.New64a()
			h.Write([]byte(norm))
			return fmt.Sprintf("X_%X", h.Sum64())
		}}
}

func run(text string, env *Env) string {
	return Transform(text, Labels(TableAliases(text, env)), env).Text
}

func TestSpecExample(t *testing.T) {
	in := "SELECT /*+ INDEX(o ORD_CUST_IX) */ o.order_no, o.amount FROM shop.orders o\n" +
		"WHERE o.customer_id = :cust AND o.type = 'NEW' AND o.created_at > SYSDATE - 30 -- dashboard"
	want := "SELECT /*+ INDEX(a1 X_ORD_CUST_IX) */ a1.X_ORDER_NO, a1.X_AMOUNT FROM X_SHOP.X_ORDERS a1\n" +
		"WHERE a1.X_CUSTOMER_ID = :b1 AND a1.type = ?s1 AND a1.X_CREATED_AT > SYSDATE - ?n1 "
	if got := run(in, readable()); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestCases(t *testing.T) {
	cases := []struct{ in, want string }{
		// одинаковые литералы — одна метка; bind по порядку первого появления
		{"select 1 from t where a = 'x' and b = 'x' and c = :2 and d = :1 and e = :2",
			"select ?n1 from X_T where X_A = ?s1 and X_B = ?s1 and X_C = :b1 and X_D = :b2 and X_E = :b1"},
		// q-кавычки, N'…', даты и интервалы
		{"select q'[it's]', N'abc', DATE '2026-01-01', TIMESTAMP '2026-01-01 10:00:00', INTERVAL '5' DAY from dual",
			"select ?s1, ?s2, ?d1, ?d2, ?i1 DAY from dual"},
		// алиасы: подзапрос, JOIN, UPDATE; алиас колонки остаётся именем
		{"select x.id cid from (select c.id from cl c) x join p q on q.cid = x.id",
			"select a2.X_ID X_CID from (select a1.X_ID from X_CL a1) a2 join X_P a3 on a3.X_CID = a2.X_ID"},
		{"update orders o set o.status = 'A' where o.id = :id",
			"update X_ORDERS a1 set a1.X_STATUS = ?s1 where a1.X_ID = :b1"},
		// встроенное остаётся: функции, v$, DBMS_, системные имена
		{"select nvl(max(s.sid),0) from v$session s, dual where dbms_lob.getlength(sys_c0012) > 0",
			"select nvl(max(a1.X_SID),?n1) from v$session a1, dual where dbms_lob.getlength(sys_c0012) > ?n1"},
		// предикаты плана: имена в кавычках, алиасы из текста того же sql_id
		{`"C"."ID"="CS"."CLIENT_ID" AND UPPER("L"."LOGIN") LIKE UPPER('%x%')`,
			`X_C.X_ID=X_CS.X_CLIENT_ID AND UPPER(X_L.X_LOGIN) LIKE UPPER(?s1)`},
		// служебная метка Oracle в комментарии остаётся меткой, остальной текст комментария — нет
		{"/* SQL Analyze(224,1) */ SELECT /*+ INDEX(o HP_ORDERS_STATUS) */ MAX(CREATED) FROM APP.T o",
			"/* SQL Analyze */ SELECT /*+ INDEX(a1 X_HP_ORDERS_STATUS) */ MAX(X_CREATED) FROM X_APP.X_T a1"},
		{"SELECT /* OPT_DYN_SAMP secret */ COUNT(*) FROM T", "SELECT /* OPT_DYN_SAMP */ COUNT(*) FROM X_T"},
		// обычные комментарии удаляются, имя в кавычках вне обычного вида — Q_
		{"select /* secret_table */ \"MixedCase\" from t -- tail\n",
			"select   Q_MixedCase from X_T \n"},
		// обрезанный текст: незакрытая строка маскируется до конца
		{"select * from t where a = 'unterminated secr", "select * from X_T where X_A = ?s1"},
		// PL/SQL: присваивание не bind, :new — bind
		{"begin x := :new.y; end;", "begin X_X := :b1.X_Y; end;"},
		// числа
		{"select 1.5e3, .5, 10f from dual where x between 1 and 2", "select ?n1, ?n2, ?n3 from dual where X_X between ?n4 and ?n5"},
		// query block в подсказке
		{"select /*+ LEADING(@SEL$1 a) USE_NL(u) */ * from t a, u", "select /*+ LEADING(@SEL$1 a1) USE_NL(X_U) */ * from X_T a1, X_U"},
		// алиас, совпадающий со встроенным пакетом, — всё равно алиас; колонка после него — имя
		{"select htp.port_name from ports htp where lower(htp.port_name) = :p",
			"select a1.X_PORT_NAME from X_PORTS a1 where lower(a1.X_PORT_NAME) = :b1"},
		// служебные подсказки и встроенные процедуры остаются
		{"select /*+ NO_MONITORING USE_WEAK_NAME_RESL */ width_bucket(x, 0, 1, 2) from t",
			"select /*+ NO_MONITORING USE_WEAK_NAME_RESL */ width_bucket(X_X, ?n1, ?n2, ?n3) from X_T"},
		{"begin raise_application_error(-20001, 'x'); end;", "begin raise_application_error(-?n1, ?s1); end;"},
		// член встроенного пакета остаётся, член таблицы в схеме SYSTEM — нет
		{"select system.stat_bkp.c1, sys.dbms_stats.get_param('X') from dual",
			"select system.X_STAT_BKP.X_C1, sys.dbms_stats.get_param(?s1) from dual"},
	}
	for _, c := range cases {
		got := run(c.in, readable())
		if got != c.want {
			t.Errorf("\nin   %s\ngot  %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestPlanAliasesFromText(t *testing.T) {
	env := readable()
	text := "SELECT c.id FROM clients c, services cs WHERE c.id = cs.client_id"
	al := Labels(TableAliases(text, env))
	got := Transform(`"C"."ID"="CS"."CLIENT_ID"`, al, env).Text
	if got != "a1.X_ID=a2.X_CLIENT_ID" {
		t.Fatalf("got %s", got)
	}
}

// Свойство: ни один исходный идентификатор и литерал не выжил (pseudonymization.md, 8).
func TestNothingSurvives(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	word := func() string {
		const letters = "bcdfghjkmnpqrstvwxz"
		n := 5 + r.Intn(6)
		b := make([]byte, n)
		for i := range b {
			b[i] = letters[r.Intn(len(letters))]
		}
		return "zq" + string(b)
	}
	templates := []string{
		"SELECT /*+ INDEX(%[1]s %[2]s) */ %[1]s.%[3]s, %[4]s FROM %[5]s.%[6]s %[1]s WHERE %[1]s.%[3]s = '%[7]s' AND %[4]s > %[8]d",
		"select * from \"%[6]s\" where \"%[3]s\" = q'{%[7]s}' -- %[2]s\n and x = :%[4]s",
		"UPDATE %[6]s SET %[3]s = N'%[7]s' WHERE %[4]s IN (SELECT %[3]s FROM %[5]s WHERE %[2]s = DATE '%[7]s') /* %[1]s */",
		"\"%[1]s\".\"%[3]s\"=:B1 AND \"%[4]s\" LIKE '%%%[7]s%%' AND %[8]d < \"%[1]s\".\"%[2]s\"",
		"begin %[5]s.%[6]s(p_%[3]s => '%[7]s', p_n => %[8]d); end;",
		"select %[3]s from %[6]s@%[2]s where %[4]s = '%[7]s",
	}
	env := opaque()
	for i := 0; i < 2000; i++ {
		ws := []any{word(), word(), word(), word(), word(), word(), word() + " " + word(), 100000 + r.Intn(900000)}
		tpl := templates[i%len(templates)]
		text := fmt.Sprintf(tpl, ws...)
		if i%3 == 0 {
			text = text[:len(text)*2/3] // обрезанный текст
		}
		out := strings.ToLower(run(text, env))
		for _, w := range ws[:7] {
			for _, part := range strings.Fields(w.(string)) {
				if strings.Contains(text, part) && strings.Contains(out, strings.ToLower(part)) {
					t.Fatalf("%q survived\nin  %s\nout %s", part, text, out)
				}
			}
		}
		num := fmt.Sprint(ws[7])
		if strings.Contains(text, num) && strings.Contains(out, num) {
			t.Fatalf("number survived\nin  %s\nout %s", text, out)
		}
	}
}
