# dbtun-collector: запуск одного варианта проверки ОС. ТОЛЬКО ЧТЕНИЕ.
#   bash lib/os_run.sh checks/<id>/linux.sh
# Вариант объявляет функцию check; строки — в stdout, маркер конца — только если check вернула 0.
OS_LIB=$(cd "$(dirname "$0")" && pwd)
. "$OS_LIB/os.sh"
. "$1" || exit 3
check
_rc=$?
[ $_rc -eq 0 ] && printf '#dbtun-end\n'
exit $_rc
