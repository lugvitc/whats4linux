//go:build !windows

package misc

import (
	"context"
	"os/exec"
)

// FFmpegCommand runs the FFmpeg installed on PATH.
func FFmpegCommand(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "ffmpeg", args...)
}
