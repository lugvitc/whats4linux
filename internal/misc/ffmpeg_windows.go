package misc

import (
	"context"
	"os/exec"
	"syscall"
)

// FFmpegCommand keeps thumbnail generation and voice notes from flashing
// a console window when launched from the Windows GUI.
func FFmpegCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
