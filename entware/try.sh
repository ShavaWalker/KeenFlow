#!/bin/sh
set -eu
umask 077
export PATH=/opt/sbin:/opt/bin:/usr/sbin:/usr/bin:/sbin:/bin
export GOMAXPROCS=2
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { echo "Запустите тест от root в Entware"; exit 1; }
[ -d /opt/etc/init.d ] || { echo "Entware не найден"; exit 1; }
host=${1:-127.0.0.1}
port=${2:-18787}
. ./check-bin.sh
if [ "$host" = 127.0.0.1 ]; then
 echo "Локальный запуск. Для доступа с компьютера нужен туннель SSH. См. README.md."
fi
echo "Тест на копиях. Служба и автозапуск не устанавливаются."
exec "./$bin" -try -listen "$host:$port"
