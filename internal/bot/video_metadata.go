package bot

// Client-side video presentation for bot uploads.
//
// Telegram does not probe a video a bot uploads: duration, pixel size,
// the poster frame and the streaming flag are taken from the request.
// Omit them and clients have nothing to draw - the message renders as a
// black card with "00:00" and a download arrow, so a member must fetch
// the whole file before the first frame appears. Filling them in is what
// makes the same bytes play inline with a poster.

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

const (
	// videoProbeTimeout bounds one ffprobe run. ffprobe reads only the
	// container headers, so any run near this cap is already a stall.
	videoProbeTimeout = 10 * time.Second

	// videoThumbnailTimeout bounds one ffmpeg poster-frame extraction.
	videoThumbnailTimeout = 20 * time.Second

	// videoThumbnailPrefix names the poster inside the per-job work
	// directory. The downloader writes video.<ext> there; this never
	// collides with it.
	videoThumbnailName = "thumb.jpg"

	// videoThumbnailMaxSide is Telegram's documented thumbnail ceiling
	// (width and height must not exceed 320).
	videoThumbnailMaxSide = 320

	// videoThumbnailMaxBytes is Telegram's documented thumbnail size
	// ceiling: a larger JPEG makes sendVideo reject the attachment.
	videoThumbnailMaxBytes = 200 * 1024
)

// videoMetadata is the ffprobe-derived subset a video message carries.
type videoMetadata struct {
	// Duration in whole seconds, rounded like Telegram's own display.
	Duration int
	Width    int
	Height   int
}

// probeVideoMetadata reports duration and pixel dimensions of path.
// Package-level so tests can substitute a stub, exactly like
// ffprobeHasAudio.
//
// ok=false means "unknown, send without metadata": a missing or failing
// ffprobe must never cost the repost - the video still arrives, just
// without the inline-friendly card.
var probeVideoMetadata = defaultProbeVideoMetadata

// defaultProbeVideoMetadata runs ffprobe over the first video stream and
// the container format. It asks for JSON so duration (which ffprobe
// always prints as a decimal string) and integer dimensions parse in one
// pass without delimiter guessing.
func defaultProbeVideoMetadata(path string) (videoMetadata, bool) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return videoMetadata{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), videoProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "format=duration:stream=width,height",
		"-of", "json",
		path,
	)
	output, err := cmd.Output()
	if err != nil {
		return videoMetadata{}, false
	}

	var probe struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &probe); err != nil {
		return videoMetadata{}, false
	}
	if len(probe.Streams) == 0 {
		return videoMetadata{}, false
	}

	meta := videoMetadata{
		Width:  probe.Streams[0].Width,
		Height: probe.Streams[0].Height,
	}
	// ffprobe prints duration as a decimal string. Without it the card
	// would show "00:00" again, so an unparsable value is "unknown".
	seconds, err := strconv.ParseFloat(probe.Format.Duration, 64)
	if err != nil || seconds <= 0 {
		return videoMetadata{}, false
	}
	// Telegram stores whole seconds; a 0 from rounding a 0.4s clip would
	// be the same broken card, so floor at one second.
	meta.Duration = int(math.Round(seconds))
	if meta.Duration < 1 {
		meta.Duration = 1
	}
	if meta.Width <= 0 || meta.Height <= 0 {
		return videoMetadata{}, false
	}
	return meta, true
}

// thumbnailForVideo renders a poster frame of path into workDir and
// reports the JPEG path. Package-level so tests can substitute a stub.
//
// false means "send without a poster" and is never fatal: Telegram
// accepts a video without a thumbnail, it just shows a plain card.
var thumbnailForVideo = defaultThumbnailForVideo

// defaultThumbnailForVideo extracts one frame near the start, scaled to
// fit Telegram's 320px box without upscaling a small source, and rejects
// the result if it somehow exceeds the documented size ceiling.
func defaultThumbnailForVideo(path, workDir string) (string, bool) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), videoThumbnailTimeout)
	defer cancel()

	dst := filepath.Join(workDir, videoThumbnailName)
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-v", "error",
		"-y",
		// 0.1s in: the very first frame of a Short is often black.
		"-ss", "0.1",
		"-i", path,
		"-frames:v", "1",
		// Fit inside 320x320; min() keeps a 720x1280 portrait at
		// 180x320 instead of upscaling it to 320x569.
		"-vf", "scale=w='min(320,iw)':h='min(320,ih)':force_original_aspect_ratio=decrease",
		"-q:v", "6",
		dst,
	)
	if err := cmd.Run(); err != nil {
		return "", false
	}

	fi, err := os.Stat(dst)
	if err != nil || fi.Size() == 0 || fi.Size() > videoThumbnailMaxBytes {
		return "", false
	}
	return dst, true
}
