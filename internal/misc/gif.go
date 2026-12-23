package misc

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

// GIFToMP4 converts an animated GIF into an MP4 for WhatsApp's GIF playback:
// H.264, no audio, even dimensions (yuv420p requires them) and the moov box
// first so the receiver can stream it. It runs the bundled FFmpeg.
func GIFToMP4(ctx context.Context, src, dst string) error {
	cmd := FFmpegCommand(ctx,
		"-nostdin", "-loglevel", "error", "-y",
		"-i", src,
		"-an",
		"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
		"-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
		dst,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("gif to mp4: %w: %s", err, msg)
		}
		return fmt.Errorf("gif to mp4: %w", err)
	}
	return nil
}
