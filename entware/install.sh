#!/bin/sh
set -eu
umask 077
export PATH=/opt/sbin:/opt/bin:/usr/sbin:/usr/bin:/sbin:/bin
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { echo "Запустите установку от root в Entware"; exit 1; }
[ -d /opt/etc/init.d ] || { echo "Entware не найден"; exit 1; }
if [ ! -x /opt/sbin/xkeen ] && [ ! -x /opt/bin/xkeen ]; then
 echo "Нужна установленная утилита XKeen в /opt/sbin или /opt/bin"
 exit 1
fi
host=${1:-127.0.0.1}
port=${2:-8787}
. ./check-bin.sh
dest=/opt/sbin/keenflow
init=/opt/etc/init.d/S99keenflow
if [ ! -e "$init" ]; then
 "./$bin" -listen "$host:$port" -check-listen
fi
mkdir -p /opt/var/lib/keenflow /opt/var/log /opt/var/run /opt/sbin
cp "$bin" "$dest.new"
chmod 700 "$dest.new"
"$dest.new" -listen "$host:$port" -init
if [ -x "$init" ]; then "$init" stop; fi
mv -f "$dest.new" "$dest"
cp S99keenflow "$init"
chmod 700 "$init"
echo "$host:$port" > /opt/var/lib/keenflow/listen
"$init" start
echo "Сохраните пароль в менеджере паролей. Не публикуйте панель в интернете."
if [ "$host" = 127.0.0.1 ]; then
 echo "Включён режим доступа через SSH-туннель. Инструкция в README.md."
fi
