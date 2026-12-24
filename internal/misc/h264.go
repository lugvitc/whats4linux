package misc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// H264Encoders are FFmpeg's software H.264 encoders, the better one first.
// An FFmpeg built without x264 (Fedora's ffmpeg-free) has the second.
var H264Encoders = []string{"libx264", "libopenh264"}

// ErrNoH264Encoder: the installed FFmpeg cannot encode H.264 in software.
var ErrNoH264Encoder = errors.New("this FFmpeg has no H.264 encoder")

var h264Encoder struct {
	sync.Mutex
	name string
}

// H264Encoder returns the best of H264Encoders that the installed FFmpeg
// has. It asks FFmpeg once and remembers a positive answer.
func H264Encoder(ctx context.Context) (string, error) {
	h264Encoder.Lock()
	defer h264Encoder.Unlock()
	if h264Encoder.name != "" {
		return h264Encoder.name, nil
	}
	out, err := FFmpegCommand(ctx, "-hide_banner", "-loglevel", "quiet", "-encoders").Output()
	if err != nil {
		return "", fmt.Errorf("list ffmpeg encoders: %w", err)
	}
	name := pickH264Encoder(string(out))
	if name == "" {
		return "", ErrNoH264Encoder
	}
	h264Encoder.name = name
	return name, nil
}

// pickH264Encoder finds the best known encoder in the output of
// `ffmpeg -encoders`: lines of flags, name and description.
func pickH264Encoder(list string) string {
	have := map[string]bool{}
	for line := range strings.Lines(list) {
		if f := strings.Fields(line); len(f) > 1 {
			have[f[1]] = true
		}
	}
	for _, name := range H264Encoders {
		if have[name] {
			return name
		}
	}
	return ""
}
