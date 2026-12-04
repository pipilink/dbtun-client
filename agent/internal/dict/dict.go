package dict

import (
	"regexp"
	"strings"
)

// Dict — статический словарь одного диалекта (pseudonymization.md, 3.3): что остаётся как есть. Имена — в
// нормальной форме: обычный идентификатор — верхним регистром.
type Dict struct {
	Name           string // oracle | postgres
	keywords       map[string]bool
	functions      map[string]bool
	hints          map[string]bool
	builtinNames   map[string]bool
	builtinPattern *regexp.Regexp
	builtinObject  *regexp.Regexp // квалификатор, после которого имя через точку встроенное
	defaultDB      map[string]bool
	pathCommon     map[string]bool
	pathPattern    *regexp.Regexp
	paramSafe      map[string]bool
	paramWords     map[string]bool
	knownPrograms  map[string]bool
	modulePrefixes []string
	osProcesses    map[string]bool
}

// IsKeyword — ключевое слово, тип или псевдостолбец: синтаксис, не может быть алиасом.
func (d *Dict) IsKeyword(norm string) bool { return d.keywords[norm] }

// IsFunction — встроенная функция.
func (d *Dict) IsFunction(norm string) bool { return d.functions[norm] }

// IsHint — имя подсказки (Oracle /*+ … */, PostgreSQL — pg_hint_plan).
func (d *Dict) IsHint(norm string) bool { return d.hints[norm] }

// IsBuiltinName — встроенная схема, объект, роль или системно сгенерированное имя.
func (d *Dict) IsBuiltinName(norm string) bool {
	return d.builtinNames[norm] || d.builtinPattern.MatchString(norm)
}

// IsBuiltinObject — встроенный пакет или схема: имя после него через точку тоже встроенное.
func (d *Dict) IsBuiltinObject(norm string) bool { return d.builtinObject.MatchString(norm) }

// DefaultDBName — имя базы, которое ставит сама СУБД: детектор утечек его не ищет.
func (d *Dict) DefaultDBName(norm string) bool { return d.defaultDB[norm] }

// Kept — слово остаётся видимым в тексте SQL.
func (d *Dict) Kept(norm string) bool {
	return d.keywords[norm] || d.functions[norm] || d.IsBuiltinName(norm)
}

// PathCommon — компонент пути, который остаётся как есть.
func (d *Dict) PathCommon(c string) bool {
	return d.pathCommon[strings.ToUpper(c)] || rePathVersion.MatchString(c) || d.pathPattern.MatchString(c)
}

// ParamSafe — значение параметра name уходит как есть.
func (d *Dict) ParamSafe(name string) bool { return d.paramSafe[strings.ToUpper(name)] }

// ParamWord — слово синтаксиса значения параметра.
func (d *Dict) ParamWord(w string) bool { return d.paramWords[strings.ToUpper(w)] }

// KnownProgram — имя программы до «@», которое не выдаёт клиента.
func (d *Dict) KnownProgram(p string) bool { return d.knownPrograms[strings.ToUpper(p)] }

// OSProcess — процесс ОС, который не выдаёт клиента.
func (d *Dict) OSProcess(p string) bool { return d.osProcesses[strings.ToUpper(p)] }

// BuiltinModule — модуль или программа, которые задаёт сама СУБД или стандартный инструмент.
func (d *Dict) BuiltinModule(s string) bool {
	for _, p := range d.modulePrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// Of — словарь диалекта: postgres или oracle (по умолчанию).
func Of(dialect string) *Dict {
	if dialect == "postgres" {
		return Postgres
	}
	return Oracle
}

var rePathVersion = regexp.MustCompile(`^\d+(?:\.\d+)*$|^\d{4}_\d{2}_\d{2}$|^\d{1,2}(?:c|g|i|ai)$`)

// Oracle — словарь Oracle (oracle.go).
var Oracle = &Dict{
	Name: "oracle", keywords: keywords, functions: functions, hints: hints, builtinNames: builtinNames,
	builtinPattern: builtinPatterns, builtinObject: reBuiltinPackage, defaultDB: defaultDBNames,
	pathCommon: pathCommon, pathPattern: rePathBuiltinFile, paramSafe: paramSafe, paramWords: paramWords,
	knownPrograms: knownPrograms, modulePrefixes: builtinModulePrefixes, osProcesses: osProcesses,
}
