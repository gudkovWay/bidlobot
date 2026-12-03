package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mymmrac/telego"
)

func TestYouTubeShortsDecisionTargetsOnlyExplicitShorts(t *testing.T) {
	msg := ytTestMessage("watch https://www.youtube.com/shorts/abc123?si=track.")
	act, got := youtubeShortsDecision(msg)
	if !act || got != "https://www.youtube.com/shorts/abc123?si=track" {
		t.Fatalf("decision = %v, %q", act, got)
	}

	msg.Text = "https://youtu.be/abc123?si=track"
	if act, _ := youtubeShortsDecision(msg); act {
		t.Fatal("youtu.be link must remain on the sanitizer path")
	}

	msg.Text = "visible Short"
	msg.Entities = []telego.MessageEntity{{Type: "text_link", URL: "https://youtube.com/shorts/entity-id"}}
	if act, got := youtubeShortsDecision(msg); !act || got != msg.Entities[0].URL {
		t.Fatalf("text_link decision = %v, %q", act, got)
	}

	msg.Text = "https://youtube.com/shorts/abc123"
	msg.Video = &telego.Video{FileID: "already-uploaded"}
	if act, _ := youtubeShortsDecision(msg); act {
		t.Fatal("a message with attached media must not be replaced by the Shorts path")
	}
}

func TestYouTubeShortsYtDlpArgsUseOptionalCookieJar(t *testing.T) {
	args := youtubeShortsCommandArgs(YouTubeDownloadOptions{Cookies: "/var/lib/bidlobot/youtube-cookies.txt"}, t.TempDir(), "https://youtube.com/shorts/abc")
	joined := strings.Join(args, "\x00")
	if !strings.Contains(joined, "--cookies\x00/var/lib/bidlobot/youtube-cookies.txt") {
		t.Fatalf("cookie jar missing from args: %q", joined)
	}
	if strings.Contains(joined, "cookie-value") {
		t.Fatal("cookie contents must never be passed as an argument")
	}
}

// stubVideoPresentation replaces the ffprobe/ffmpeg seams so the pipeline
// tests do not depend on the host tools or on real video bytes.
func stubVideoPresentation(t *testing.T, meta videoMetadata, metaOK, withThumb bool) {
	t.Helper()
	oldProbe, oldThumb := probeVideoMetadata, thumbnailForVideo
	t.Cleanup(func() { probeVideoMetadata, thumbnailForVideo = oldProbe, oldThumb })

	probeVideoMetadata = func(string) (videoMetadata, bool) { return meta, metaOK }
	thumbnailForVideo = func(string, string) (string, bool) {
		if !withThumb {
			return "", false
		}
		path := filepath.Join(t.TempDir(), "thumb.jpg")
		if err := os.WriteFile(path, []byte("jpeg"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path, true
	}
}

// A bot upload with no duration/size/poster/streaming flag is what clients
// render as a black "00:00" card that must be downloaded first; the repost
// must carry all four.
func TestProcessYouTubeShortSendsPlayableVideoCard(t *testing.T) {
	oldFFprobe := ffprobeHasAudio
	ffprobeHasAudio = func(string) bool { return true }
	defer func() { ffprobeHasAudio = oldFFprobe }()

	stubVideoPresentation(t, videoMetadata{Duration: 42, Width: 720, Height: 1280}, true, true)

	videoPath := filepath.Join(t.TempDir(), "short.mp4")
	if err := os.WriteFile(videoPath, []byte("synthetic video"), 0o600); err != nil {
		t.Fatal(err)
	}
	snd := &recYTSender{}
	msg := ytTestMessage("https://youtube.com/shorts/abc")
	processYouTubeShort(context.Background(), snd, testLogger(), nil,
		YouTubeDownloadOptions{}, msg, msg.Text, videoPath)

	if len(snd.Videos) != 1 {
		t.Fatalf("videos = %d, want 1", len(snd.Videos))
	}
	got := snd.Videos[0]
	if got.Duration != 42 || got.Width != 720 || got.Height != 1280 {
		t.Errorf("metadata = %ds %dx%d, want 42s 720x1280", got.Duration, got.Width, got.Height)
	}
	if !got.SupportsStreaming {
		t.Error("SupportsStreaming must be set so clients play instead of demanding a download")
	}
	if got.Thumbnail == nil {
		t.Fatal("thumbnail missing: clients fall back to the black card")
	}
	if got.Thumbnail.File == nil {
		t.Error("thumbnail must be uploaded as a file, not a reused file_id")
	}
}

// A failed probe costs the presentation data, never the repost.
func TestProcessYouTubeShortWithoutProbesStillReposts(t *testing.T) {
	oldFFprobe := ffprobeHasAudio
	ffprobeHasAudio = func(string) bool { return true }
	defer func() { ffprobeHasAudio = oldFFprobe }()

	stubVideoPresentation(t, videoMetadata{}, false, false)

	videoPath := filepath.Join(t.TempDir(), "short.mp4")
	if err := os.WriteFile(videoPath, []byte("synthetic video"), 0o600); err != nil {
		t.Fatal(err)
	}
	snd := &recYTSender{}
	msg := ytTestMessage("https://youtube.com/shorts/abc")
	processYouTubeShort(context.Background(), snd, testLogger(), nil,
		YouTubeDownloadOptions{}, msg, msg.Text, videoPath)

	if len(snd.Videos) != 1 || len(snd.Deletes) != 1 {
		t.Fatalf("videos=%d deletes=%d, want 1/1", len(snd.Videos), len(snd.Deletes))
	}
	got := snd.Videos[0]
	if got.Thumbnail != nil || got.Duration != 0 {
		t.Errorf("probe-less repost must not invent metadata: %+v", got)
	}
	if !got.SupportsStreaming {
		t.Error("streaming flag does not depend on ffprobe")
	}
}

func TestProcessYouTubeShortRepostsBeforeDelete(t *testing.T) {
	oldFFprobe := ffprobeHasAudio
	ffprobeHasAudio = func(string) bool { return true }
	defer func() { ffprobeHasAudio = oldFFprobe }()

	stubVideoPresentation(t, videoMetadata{}, false, false)

	videoPath := filepath.Join(t.TempDir(), "short.mp4")
	if err := os.WriteFile(videoPath, []byte("synthetic video"), 0o600); err != nil {
		t.Fatal(err)
	}
	snd := &recYTSender{}
	msg := ytTestMessage("https://youtube.com/shorts/abc?si=track")
	processYouTubeShort(context.Background(), snd, testLogger(), nil,
		YouTubeDownloadOptions{}, msg, msg.Text, videoPath)

	if len(snd.Videos) != 1 {
		t.Fatalf("videos = %d, want 1", len(snd.Videos))
	}
	if len(snd.Deletes) != 1 {
		t.Fatalf("deletes = %d, want 1", len(snd.Deletes))
	}
	if strings.Contains(snd.Videos[0].Caption, "si=track") {
		t.Fatalf("caption retained tracking parameter: %q", snd.Videos[0].Caption)
	}
	if !strings.Contains(snd.Videos[0].Caption, "shorts/abc") {
		t.Fatalf("caption lost source link: %q", snd.Videos[0].Caption)
	}
}
