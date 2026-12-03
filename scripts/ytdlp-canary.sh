#!/usr/bin/env bash
# scripts/ytdlp-canary.sh - hourly probe that the host yt-dlp can still
# download a YouTube Short.
#
# Probes with the SAME arguments the bot uses for a Shorts download (keep in
# sync with youtubeShortsFormatSelector / youtubeShortsSortPreference /
# youtubeShortsMaxFilesize in internal/bot/youtube_shorts.go) and alerts the
# owner in DM when every probe fails.
#
# Failure this catches (2026-12-03): an outdated yt-dlp cannot solve the
# current YouTube JS challenge, YouTube then serves SABR-only manifests and
# the format selector resolves nothing -> "Requested format is not available"
# -> the bot declines every Short. --simulate resolves formats without
# downloading, so an hourly run costs no bandwidth.
#
# Installed on the VPS by deploy/systemd/bidlobot-ytdlp-canary.service as
# /usr/local/lib/bidlobot-ytdlp-canary/canary.sh. See
# docs/llm/71_ytdlp_shorts_canary.md for the full runbook.
#
# Exit: 0 healthy, 1 degraded, 2 configuration/execution problem.
set -u

PROBES=(5dTMjfHZhXY ONQMa-llAIc)
JAR=/var/lib/bidlobot/.secrets/youtube.cookies.txt
STATE=/var/lib/bidlobot/.ytdlp-canary.state
REPEAT=21600
FORMAT='b[height<=1280][width<=1280][ext=mp4][vcodec^=avc1]'
SORT='res:720,vcodec:h264,ext:mp4'

log() { printf '%s canary: %s\n' "$(date -Is)" "$*"; }

alert() {
	local text="$1"
	if [ -z "${TG_BOT_TOKEN:-}" ] || [ -z "${BOT_OWNER_ID:-}" ]; then
		log "alert skipped: TG_BOT_TOKEN/BOT_OWNER_ID are not in the environment"
		return 1
	fi
	if curl -fsS --max-time 20 -o /dev/null \
		--data-urlencode "chat_id=$BOT_OWNER_ID" \
		--data-urlencode "text=$text" \
		"https://api.telegram.org/bot$TG_BOT_TOKEN/sendMessage"; then
		log "alert delivered"
		return 0
	fi
	log "alert delivery FAILED"
	return 1
}

if [ "${1:-}" = "--test-alert" ]; then
	alert "🧪 Shorts-канарейка: тестовое сообщение. Проверено $(date -Is): yt-dlp $(yt-dlp --version), $JAR." || exit 2
	exit 0
fi

jar=$(mktemp) || { log "mktemp failed"; exit 2; }
trap 'rm -f "$jar"' EXIT
chmod 600 "$jar"
if [ -r "$JAR" ]; then
	cp -- "$JAR" "$jar" || log "cookie copy failed; probing anonymously"
else
	log "cookie jar $JAR unreadable; probing anonymously"
fi

version=$(yt-dlp --version 2>/dev/null || echo missing)
log "yt-dlp $version"

fails=0
for id in "${PROBES[@]}"; do
	if timeout 120 yt-dlp --simulate --no-playlist --js-runtimes deno \
		--max-filesize 50M -f "$FORMAT" -S "$SORT" \
		--cookies "$jar" "https://www.youtube.com/watch?v=$id" >/dev/null 2>&1; then
		log "probe $id ok"
	else
		log "probe $id FAILED"
		fails=$((fails + 1))
	fi
done
total=${#PROBES[@]}
now=$(date +%s)

state=ok
since=0
if [ -r "$STATE" ]; then
	read -r state since <"$STATE" || true
	case "$state" in
	ok | fail) ;;
	*) state=ok since=0 ;;
	esac
fi
case "$since" in '' | *[!0-9]*) since=0 ;; esac

if [ "$fails" -eq 0 ]; then
	if [ "$state" = fail ]; then
		alert "✅ Shorts-канарейка: yt-dlp $version снова скачивает шортсы (сломано было с $(date -d "@$since" '+%d.%m %H:%M'))."
	fi
	printf 'ok 0\n' >"$STATE"
	exit 0
fi

if [ "$state" != fail ] || [ $((now - since)) -ge "$REPEAT" ]; then
	alert "⚠️ Shorts не скачиваются: yt-dlp $version провалил $fails из $total проб. Симптом — n challenge / format not available. Действие: обновить /usr/local/bin/yt-dlp (процедура в docs/llm/71_ytdlp_shorts_canary.md), старый бинарь рядом как yt-dlp.pre-<version>.bak."
	printf 'fail %s\n' "$now" >"$STATE"
fi
log "degraded: $fails/$total probes failed"
exit 1
