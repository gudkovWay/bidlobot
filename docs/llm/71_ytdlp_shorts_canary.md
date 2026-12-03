---
id: ytdlp-shorts-canary
kind: guide
touches:
  - scripts/ytdlp-canary.sh
  - deploy/systemd/bidlobot-ytdlp-canary.service
  - deploy/systemd/bidlobot-ytdlp-canary.timer
written: 2026-12-03
updated: 2026-12-03
---

# yt-dlp Shorts canary (native VPS deployment)

Operational guide for the one dependency that can silently disable the
whole Shorts repost: the host `yt-dlp` binary. The code is fine; when
`yt-dlp` falls behind YouTube's player, **every** `/shorts/` link ends
in the decline path.

See also: [55_youtube_sanitizer.md](55_youtube_sanitizer.md) (the `si`/`is`
copy path this feature is layered on), [56_tiktok_repost.md](56_tiktok_repost.md)
(same download-and-repost shape, same `yt-dlp` fallback),
[70_deployment.md](70_deployment.md) (image pin for the Docker/k8s flow).

## 1. Incident this guide exists for

**2026-12-03, netcup VPS.** Owners posted three Shorts; the bot answered the
decline note every time (`"youtube shorts: download failed, declining"` in
`journalctl -u bidlobot`). Manual reproduction as the `bidlobot` user:

```
WARNING [youtube] [jsc] Error solving n challenge request using "deno" provider:
        TypeError: a.addOnDisposeCallback is not a function
WARNING [youtube] n challenge solving failed: Some formats may be missing
WARNING [youtube] Some web_embedded client https formats have been skipped ...
        YouTube may have enabled the SABR-only streaming experiment
WARNING Only images are available for download
ERROR   Requested format is not available
```

Chain: player JS changed (`player 21c1f4b5-main`) -> the bundled EJS solver
(`yt_dlp_ejs 0.8.0`) crashes while solving the n challenge -> YouTube serves a
SABR-only manifest (no per-format URLs) -> `youtubeShortsFormatSelector`
matches nothing -> the bot declines and keeps the original message.

Why it looked intermittent: the player variant differs per video. Videos that
got the older `b485e332` player still resolved; the ones on `21c1f4b5` did not.
`deno 2.9.8` and `bun 1.4.4` fail identically, so the runtime was never the
problem — only the `yt-dlp` release was.

Fix: `/usr/local/bin/yt-dlp` 2026.10.26 -> 2026.11.23. Both reported links
downloaded with the bot's exact arguments (MP4/H.264 720x1280 + AAC).

## 2. Host layout (native, not Docker)

| What | Where |
|------|-------|
| Bot binary | `/opt/bidlobot/bin/bidlobot` |
| Bot unit | `/etc/systemd/system/bidlobot.service` (`User=bidlobot`) |
| ffmpeg PATH drop-in | `bidlobot.service.d/comment-media.conf` -> `/opt/bidlobot/runtime/ffmpeg-9.0.2-*/bin` |
| Cookie drop-in | `bidlobot.service.d/youtube.conf` -> `YOUTUBE_COOKIES=/var/lib/bidlobot/.secrets/youtube.cookies.txt` |
| Env file | `/etc/bidlobot/env` (0640 root:bidlobot) |
| yt-dlp | `/usr/local/bin/yt-dlp` (standalone `yt-dlp_linux`, no updater) |
| JS runtime | `/usr/local/bin/deno` 2.9.8 (`/opt/bidlobot/install/deno-2.9.8`), `bun` 1.4.4 in `/opt/bidlobot/bin` |

`yt-dlp` is **not** updated automatically and is deliberately pinned per
release. Nothing on the host notices when the pin rots — that is what the
canary below is for.

## 3. Canary

Installed 2026-12-03 on the netcup VPS. The canonical copies live in this repo:

| Repo file | Installed as |
|-----------|--------------|
| `scripts/ytdlp-canary.sh` | `/usr/local/lib/bidlobot-ytdlp-canary/canary.sh` (0755 root:root) |
| `deploy/systemd/bidlobot-ytdlp-canary.service` | `/etc/systemd/system/bidlobot-ytdlp-canary.service` |
| `deploy/systemd/bidlobot-ytdlp-canary.timer` | `/etc/systemd/system/bidlobot-ytdlp-canary.timer` |

Host state: `EnvironmentFile=/etc/bidlobot/env` supplies `TG_BOT_TOKEN` and
`BOT_OWNER_ID`; the state file is `/var/lib/bidlobot/.ytdlp-canary.state`
(`ok 0` or `fail <epoch>`).

What it does: copies the live cookie jar to a temp file (so the canary can
never rewrite the bot's jar), then runs

```
yt-dlp --simulate --no-playlist --js-runtimes deno --max-filesize 50M \
  -f 'b[height<=1280][width<=1280][ext=mp4][vcodec^=avc1]' \
  -S 'res:720,vcodec:h264,ext:mp4' --cookies <copy> \
  https://www.youtube.com/watch?v=<probe id>
```

`--simulate` resolves formats without downloading, so an hourly run costs no
bandwidth. The selector and sort string **must stay identical** to
`youtubeShortsFormatSelector` / `youtubeShortsSortPreference` /
`youtubeShortsMaxFilesize` in `internal/bot/youtube_shorts.go` — a canary that
probes different arguments proves nothing about the bot.

Two probes are configured (`PROBES` in the script). Alert policy:

- any probe succeeding -> healthy, state `ok 0`;
- **all** probes failing -> one Telegram DM to `BOT_OWNER_ID` via the bot
  token, then at most one repeat per 6h while it stays broken;
- broken -> healthy transition -> one "снова работает" DM.

Two probes instead of one is deliberate: a single Short can be deleted, which
would look exactly like a broken downloader. A dead probe id is itself an
alarm condition (probe `ok` lines stop appearing in the journal) - replace the
id then.

Manual run / inspection:

```sh
systemctl start bidlobot-ytdlp-canary.service
journalctl -u bidlobot-ytdlp-canary --since -1h
systemctl list-timers bidlobot-ytdlp-canary.timer
```

## 4. Bump procedure

Run as root on the host. Never edit the binary in place without the backup.

```sh
# 1. current version and backup
/usr/local/bin/yt-dlp --version
cp -a /usr/local/bin/yt-dlp /usr/local/bin/yt-dlp.pre-$(date +%Y%m%d).bak

# 2. official standalone release (same artifact type already on the host)
cd /tmp
curl -sSLfO https://github.com/yt-dlp/yt-dlp/releases/download/<VERSION>/yt-dlp_linux
chmod +x yt-dlp_linux && ./yt-dlp_linux --version

# 3. install
install -m 0755 /tmp/yt-dlp_linux /usr/local/bin/yt-dlp
/usr/local/bin/yt-dlp --version

# 4. canary (probes both references, writes the state file)
systemctl start bidlobot-ytdlp-canary.service
systemctl show -p Result --value bidlobot-ytdlp-canary.service   # expect success

# 5. real end-to-end, bot arguments, as the bot user
su -s /bin/bash bidlobot -c 'cd /tmp && PATH=/opt/bidlobot/bin:$PATH yt-dlp \
  --js-runtimes deno --no-playlist --no-progress --max-filesize 50M \
  -f "b[height<=1280][width<=1280][ext=mp4][vcodec^=avc1]" \
  -S "res:720,vcodec:h264,ext:mp4" \
  --cookies /var/lib/bidlobot/.secrets/youtube.cookies.txt \
  -o "/tmp/vfy-%(id)s.%(ext)s" "https://www.youtube.com/watch?v=<a real short>"
# expect: Download completed / FixupM3u8, then delete the file
```

No bot restart is needed: `yt-dlp` is a subprocess, the running binary never
loads it. Prove audio too, since the repost has an audio gate:

```sh
/opt/bidlobot/runtime/ffmpeg-9.0.2-*/bin/ffprobe -v error \
  -show_entries stream=codec_type,codec_name,width,height -of csv=p=0 /tmp/vfy-*.mp4
# expect: aac,audio and h264,video,720,1280
```

Rollback: `cp -a /usr/local/bin/yt-dlp.pre-<date>.bak /usr/local/bin/yt-dlp`.

## 5. Failure triage

| Journal symptom | Meaning | Action |
|---|---|---|
| `n challenge solving failed` + `SABR-only` | `yt-dlp` too old for the current player | bump (§4) |
| `Requested format is not available`, formats listed | selector no longer matches any combined stream | check `--list-formats`; the bot's `-f` may need a new bracket if YouTube drops progressive MP4/H.264 |
| `Sign in to confirm you're not a bot` | cookie jar dead or IP blocked | refresh `youtube.cookies.txt` (owned by `bidlobot`, 0600) |
| Canary ok but Shorts still declined | not a download problem: upload/file stat/audio gate | read `youtube shorts:` lines in `journalctl -u bidlobot` |

## 6. Limits

- The canary proves **format resolution**, not the Telegram upload path, the
  file-size check or the audio gate.
- The canary is host-local: the Docker/k8s flow keeps its own pin through the
  `YT_DLP_VERSION` build arg ([70_deployment.md](70_deployment.md)); bumping
  one does not bump the other.
- The alert depends on the bot token in `/etc/bidlobot/env`; if the token is
  invalid the canary logs `alert delivery FAILED` and the journal is the only
  channel.
- `yt-dlp` remains pinned by policy: do not add an auto-updater. Bump on the
  canary alert, under §4.
