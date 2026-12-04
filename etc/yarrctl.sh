#!/bin/sh
# yarrctl.sh start|stop|restart|status — run yarr (with tg2rss built in) in the background.
# Works in Termux (Android) and on macOS/Linux. Files live in $YARR_HOME (default ~):
#   yarr  yarr.db  .yarr-auth ("user:pass")  rules.json  yarr.log  yarr.pid  cf.log  cf.pid
# Settings (override via environment):
#   YARR_ADDR=127.0.0.1:7070   YARR_REFRESH_RATE=10m   TG2RSS_CACHE_SIZE=256
#   YARR_DNS=1.1.1.1:53        resolver override (default only on Termux; empty = system resolver)
#   TG2RSS_PUBLIC_URL=https://your.domain/ext/tg2rss   (only if you read via a tunnel)
#   TUNNEL_NAME=mynews         cloudflared tunnel to run alongside; set empty to disable
set -u
DIR=${YARR_HOME:-$HOME}
cd "$DIR" || exit 1

export YARR_ADDR=${YARR_ADDR:-127.0.0.1:7070}
export YARR_REFRESH_RATE=${YARR_REFRESH_RATE:-10m}
export YARR_AUTHFILE=${YARR_AUTHFILE:-$DIR/.yarr-auth}
export TG2RSS_RULES=${TG2RSS_RULES:-$DIR/rules.json}
# Termux has no resolv.conf, so there yarr needs an explicit DNS server (YARR_DNS); elsewhere use the system resolver.
case "${PREFIX:-}" in *com.termux*) DEFAULT_DNS=1.1.1.1:53 ;; *) DEFAULT_DNS= ;; esac
export YARR_DNS=${YARR_DNS-$DEFAULT_DNS}
export GOMEMLIMIT=${GOMEMLIMIT:-32MiB} GOGC=${GOGC:-50}
TUNNEL_NAME=${TUNNEL_NAME-mynews}

alive() { [ -f "$1" ] && kill -0 "$(cat "$1")" 2>/dev/null; }

stop_one() { # pidfile name
  alive "$1" || { rm -f "$1"; return 0; }
  pid=$(cat "$1"); kill "$pid" 2>/dev/null
  i=0; while kill -0 "$pid" 2>/dev/null && [ $i -lt 20 ]; do sleep 0.5; i=$((i+1)); done
  kill -0 "$pid" 2>/dev/null && { echo "$2 did not exit, killing"; kill -9 "$pid"; }
  rm -f "$1"; echo "$2 stopped"
}

start() {
  if alive yarr.pid; then echo "yarr already running (pid $(cat yarr.pid))"; return 0; fi
  [ -x ./yarr ] || { echo "missing executable $DIR/yarr"; return 1; }
  [ -f "$YARR_AUTHFILE" ] || echo "warning: no $YARR_AUTHFILE, starting WITHOUT login"
  command -v termux-wake-lock >/dev/null 2>&1 && termux-wake-lock
  nohup ./yarr -db "$DIR/yarr.db" >>yarr.log 2>&1 &
  echo $! > yarr.pid
  if [ -n "$TUNNEL_NAME" ] && command -v cloudflared >/dev/null 2>&1 && ! alive cf.pid; then
    nohup cloudflared tunnel --protocol http2 --edge-ip-version 4 run "$TUNNEL_NAME" >>cf.log 2>&1 &
    echo $! > cf.pid
  fi
  sleep 1
  alive yarr.pid && echo "yarr started (pid $(cat yarr.pid)) on $YARR_ADDR, log: $DIR/yarr.log" \
                 || { echo "yarr failed to start, see $DIR/yarr.log"; rm -f yarr.pid; return 1; }
}

stop() {
  stop_one cf.pid cloudflared
  stop_one yarr.pid yarr
  command -v termux-wake-unlock >/dev/null 2>&1 && termux-wake-unlock
  return 0
}

status() {
  alive yarr.pid && echo "yarr running (pid $(cat yarr.pid))" || echo "yarr not running"
  [ -f cf.pid ] && { alive cf.pid && echo "cloudflared running (pid $(cat cf.pid))" || echo "cloudflared not running"; }
  return 0
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  restart) stop; start ;;
  status) status ;;
  *) echo "usage: $0 start|stop|restart|status"; exit 2 ;;
esac
