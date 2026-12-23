# Sourced by try.sh and install.sh after setting host and port.
arch=$(uname -m)
case "$arch" in
 aarch64*|arm64*) target=arm64 ;;
 armv7*|armv8l) target=arm ;;
 mipsel*|mipsle*) target=mipsle ;;
 mips*)
  case "$(opkg print-architecture 2>/dev/null || true)" in
   *mipsel*|*mipsle*) target=mipsle ;;
   *mips-*) target=mips ;;
   *) case "$(od -An -tu1 -j5 -N1 /opt/bin/opkg 2>/dev/null | tr -d ' ')" in
      1) target=mipsle ;;
      2) target=mips ;;
      *) echo "Не удалось определить порядок байтов MIPS"; exit 1 ;;
      esac ;;
  esac ;;
 *) echo "Архитектура $arch не поддерживается"; exit 1 ;;
esac
echo "KeenFlow 1.3.14 • $target"
bin="bin/keenflow-$target"
[ -f "$bin" ] || { echo "Не найден $bin"; exit 1; }
expected=$(awk -v path="$bin" '$2==path {print $1}' SHA256SUMS)
actual=$(sha256sum "$bin" | awk '{print $1}')
[ -n "$expected" ] && [ "$actual" = "$expected" ] || { echo "Контрольная сумма не совпала"; exit 1; }
case "$host" in *[!0-9.]*) echo "Укажите IPv4 роутера"; exit 1;; esac
case "$port" in *[!0-9]*) echo "Укажите порт"; exit 1;; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || { echo "Порт должен быть от 1024 до 65535"; exit 1; }
