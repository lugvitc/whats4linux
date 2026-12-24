package misc

import (
	"context"
	"os/exec"
	"slices"
	"testing"
)

func TestPickH264Encoder(t *testing.T) {
	for _, tc := range []struct{ list, want string }{
		{"Encoders:\n V..... = Video\n ------\n V....D libx264              libx264 H.264 (codec h264)\n V....D libopenh264 x\n", "libx264"},
		{" V....D libopenh264          OpenH264 (codec h264)\n V....D h264_vaapi x\n", "libopenh264"},
		// Only the name counts, not the description, and no hardware.
		{" V....D libx264rgb           libx264 H.264 RGB (codec h264)\n V..... h264_v4l2m2m x\n", ""},
		{"", ""}, {"libx264", ""},
	} {
		if got := pickH264Encoder(tc.list); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.list, got, tc.want)
		}
	}
}

func TestH264Encoder(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	reset := func() { h264Encoder.Lock(); h264Encoder.name = ""; h264Encoder.Unlock() }
	reset()
	t.Cleanup(reset)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := H264Encoder(ctx); err == nil {
		t.Fatal("answer in spite of a cancelled context")
	}
	name, err := H264Encoder(context.Background())
	if err == ErrNoH264Encoder {
		t.Skip(err)
	}
	if err != nil || !slices.Contains(H264Encoders, name) {
		t.Fatalf("%q %v", name, err)
	}
	// Remembered: works without ffmpeg from now on.
	t.Setenv("PATH", t.TempDir())
	if again, err := H264Encoder(ctx); err != nil || again != name {
		t.Fatalf("second time %q %v", again, err)
	}
	reset()
	if _, err := H264Encoder(context.Background()); err == nil {
		t.Fatal("no error without ffmpeg")
	}
}
