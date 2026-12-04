package prep

import (
	"strings"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/sqllex"
)

// Параметры сервера PostgreSQL (pg.inv.settings, класс param_value; pseudonymization.md, 16.3).

// pgPathParams — значение — путь (или список путей через запятую).
var pgPathParams = map[string]bool{"data_directory": true, "config_file": true, "hba_file": true, "ident_file": true,
	"external_pid_file": true, "ssl_cert_file": true, "ssl_key_file": true, "ssl_ca_file": true, "ssl_crl_file": true,
	"ssl_crl_dir": true, "ssl_dh_params_file": true, "log_directory": true, "stats_temp_directory": true,
	"unix_socket_directories": true, "krb_server_keyfile": true}

// pgLibParams — список библиотек.
var pgLibParams = map[string]bool{"shared_preload_libraries": true, "session_preload_libraries": true,
	"local_preload_libraries": true, "output_plugin_libraries": true, "archive_library": true}

// pgParam — значение параметра PostgreSQL. Числа, логические и enum (vartype) уходят как есть: в них нет имён.
func (t *tx) pgParam(name, v string, row map[string]string) string {
	n := strings.ToLower(name)
	if strings.TrimSpace(v) == "" {
		return v
	}
	switch row["vartype"] {
	case "bool", "integer", "real", "enum":
		return v
	}
	switch {
	case t.d.ParamSafe(name):
		return v
	case n == "cluster_name":
		return t.name(pseud.NSName, pseud.KindDB, pseud.PGNorm(v)) // как target.instance
	case n == "application_name":
		return t.app(v)
	case pgPathParams[n]:
		return list(v, func(p string) string {
			if i := strings.Index(p, ":"); i > 0 && !strings.Contains(p[:i], "/") && len(p) > i+1 && p[i+1] == '/' {
				return p[:i+1] + t.path(p[i+1:]) // FILE:/etc/krb5.keytab
			}
			return t.path(p)
		})
	case n == "listen_addresses":
		return list(v, func(h string) string {
			if h == "*" {
				return h
			}
			return t.host(h)
		})
	case n == "search_path":
		return list(v, t.searchPathItem)
	case n == "default_tablespace" || n == "temp_tablespaces":
		return list(v, func(s string) string { return t.pgIdent(s, pseud.KindTablespace) })
	case pgLibParams[n]:
		return list(v, func(l string) string {
			if dict.PGLibraries[strings.ToUpper(l)] {
				return l
			}
			return t.name(pseud.NSApp, pseud.KindApp, l)
		})
	}
	return t.text(v, true)
}

// list — элементы через запятую по отдельности, пробелы вокруг сохраняются.
func list(v string, f func(string) string) string {
	parts := strings.Split(v, ",")
	for i, p := range parts {
		core := strings.TrimSpace(p)
		if core == "" {
			continue
		}
		lead := p[:strings.Index(p, core)]
		parts[i] = lead + f(core) + p[len(lead)+len(core):]
	}
	return strings.Join(parts, ",")
}

// searchPathItem — схема из search_path: "$user", встроенные — как есть, прочие — псевдоним схемы.
func (t *tx) searchPathItem(s string) string {
	if s == `"$user"` || s == "$user" {
		return s
	}
	return t.pgIdent(s, pseud.KindSchema)
}

// pgIdent — имя из значения параметра: без кавычек сворачивается к нижнему регистру, в кавычках — как есть.
func (t *tx) pgIdent(s, kind string) string {
	exact := s
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		exact = strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	} else {
		exact = strings.ToLower(s)
	}
	key := pseud.PGNorm(exact)
	if t.d.IsBuiltinName(key) {
		return s
	}
	if kind == pseud.KindUnknown {
		kind = t.names.Kind(key, sqllex.Pos{})
	}
	return t.name(pseud.NSName, kind, key)
}
