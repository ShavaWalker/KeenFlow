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
data=/opt/var/lib/keenflow
backup=
if [ -e "$dest" ] || [ -e "$init" ]; then
 [ -x "$dest" ] && [ -x "$init" ] || { echo "Неполная установка. Проверьте $dest и $init"; exit 1; }
 grep -q '^bin=/opt/sbin/keenflow$' "$init" || { echo "Служба использует другой бинарник"; exit 1; }
 backup="$data/manual-updates/$(date +%Y%m%d-%H%M%S)-$$"
 mkdir -p "$backup"
 cp -p "$dest" "$backup/keenflow"
 cp -p "$init" "$backup/S99keenflow"
 set --
 for path in etc/xray/configs etc/mihomo/config.yaml etc/mihomo/profiles var/lib/keenflow/access.sha256 var/lib/keenflow/local.key var/lib/keenflow/local.crt var/lib/keenflow/listen var/lib/keenflow/iface; do
  if [ -e "/opt/$path" ]; then set -- "$@" "$path"; fi
 done
 if [ "$#" -gt 0 ]; then tar -C /opt -cf "$backup/configs.tar" "$@"; fi
 if [ -f "$data/listen" ]; then
  address=$(cat "$data/listen")
  host=${address%:*}
  port=${address##*:}
 fi
 echo "Резервная копия сохранена в $backup"
fi
if [ ! -e "$init" ]; then
 "./$bin" -listen "$host:$port" -check-listen
fi
mkdir -p /opt/var/lib/keenflow /opt/var/log /opt/var/run /opt/sbin
cp "$bin" "$dest.new"
chmod 700 "$dest.new"
cp S99keenflow "$init.new"
chmod 700 "$init.new"
"$dest.new" -listen "$host:$port" -init
if [ -x "$init" ] && ! "$init" stop; then
 "$init" start >/dev/null 2>&1 || true
 echo "Не удалось безопасно остановить панель"
 exit 1
fi
installed=0
if mv -f "$dest.new" "$dest" && mv -f "$init.new" "$init"; then
 if [ -z "$backup" ]; then echo "$host:$port" > "$data/listen"; fi
 if "$init" start && sleep 2 && "$init" status; then
  installed=1
  echo "Панель запущена"
 else
  if [ -z "$backup" ]; then echo "Панель не запустилась"; exit 1; fi
 fi
elif [ -z "$backup" ]; then
 echo "Не удалось установить панель"
 exit 1
fi
if [ -n "$backup" ] && [ "$installed" -ne 1 ]; then
 "$init" stop >/dev/null 2>&1 || true
 cp -p "$backup/keenflow" "$dest.new"
 mv -f "$dest.new" "$dest"
 cp -p "$backup/S99keenflow" "$init.new"
 mv -f "$init.new" "$init"
 "$init" start || { echo "Не удалось вернуть панель. Копия $backup"; exit 1; }
 echo "Обновление не удалось. Возвращена предыдущая версия"
 exit 1
fi
echo "Сохраните пароль в менеджере паролей. Не публикуйте панель в интернете."
if [ "$host" = 127.0.0.1 ]; then
 echo "Включён режим доступа через SSH-туннель. Инструкция в README.md."
fi
