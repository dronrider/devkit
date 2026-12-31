#!/bin/sh
set -eu
script_dir=$(python3 -c 'import os,sys; print(os.path.dirname(os.path.realpath(sys.argv[1])))' "$0")
if [ "$#" -ne 2 ]; then
  printf '%s\n' 'Использование: run_set.sh idle|writer|slow КАТАЛОГ' >&2
  exit 2
fi
case "$1" in
  idle|writer|slow) load=$1 ;;
  *) printf '%s\n' 'Неизвестный режим нагрузки; допустимы idle, writer, slow.' >&2; exit 2 ;;
esac
mkdir -p "$2"
for scenario in list task chat; do
  for temperature in cold warm; do
    printf '%s %s %s\n' "$load" "$scenario" "$temperature" >&2
    DK1879_LOAD=$load DK1879_SCENARIO=$scenario DK1879_TEMP=$temperature DK1879_COUNT=30 "$script_dir/run.sh" > "$2/$load-$scenario-$temperature.json"
  done
done
