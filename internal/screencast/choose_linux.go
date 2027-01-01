package screencast

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Possible: this system may be able to film the screen.
const Possible = true

// toolTimeout bounds asking GStreamer what it has. The first time after an
// update it looks at all of its plugins.
const toolTimeout = 20 * time.Second

// Seams (tests replace them).
var (
	getenv     = os.Getenv
	hasPlugin  = gstHas
	pipeSource = pipewireSource
)

// Choose asks the user what to show and returns that. The desktop portal has a
// dialog for it. On X11 without a portal any program can film the screen
// unasked, so there the caller has to ask: without agreed it is ErrAskUser.
// The user may take their time; ctx ends the question.
func Choose(ctx context.Context, agreed bool) (*Source, error) {
	encoder, err := encoderName(ctx)
	if err != nil {
		return nil, err
	}
	p, portalErr := openPortal(ctx)
	plugin := portalErr == nil && hasPlugin(ctx, "pipewiresrc")
	if plugin {
		return p.choose(ctx, encoder)
	}
	if portalErr == nil {
		p.close()
		portalErr = ErrNoPlugin
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	// Under Wayland, X11 shows other programs' windows as black at best.
	if display := getenv("DISPLAY"); display != "" && getenv("WAYLAND_DISPLAY") == "" && getenv("XDG_SESSION_TYPE") != "wayland" {
		return wholeScreen(ctx, "x11grab", display, agreed)
	}
	if portalErr == ErrNoPlugin {
		return nil, missing(ErrNoPlugin, "GStreamer has no pipewiresrc; it is in the package gst-plugin-pipewire, gstreamer1.0-pipewire or pipewire-gstreamer")
	}
	return nil, missing(ErrUnsupported, "no desktop portal for it: %v", portalErr)
}

// gstCommand runs one of GStreamer's programs. The AppImage has none, only
// plugins that do not fit the computer's own programs, so those must not be
// pointed there.
func gstCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if dir := getenv("APPDIR"); dir != "" && !strings.HasPrefix(cmd.Path, filepath.Clean(dir)+"/") {
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GST_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
	}
	return cmd
}

// gstHas reports whether GStreamer's programs and the plugin are installed.
func gstHas(ctx context.Context, plugin string) bool {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	if gstCommand(ctx, "gst-inspect-1.0", "--exists", plugin).Run() != nil {
		return false
	}
	_, err := exec.LookPath("gst-launch-1.0")
	return err == nil
}

// The files gst-launch gets, besides the usual three.
const (
	remoteFD   = 3 // the connection to PipeWire
	picturesFD = 4 // takes the pictures; standard output has messages
)

func pipewireSource(node uint32) []string {
	return []string{"pipewiresrc", "fd=" + strconv.Itoa(remoteFD), "path=" + strconv.FormatUint(uint64(node), 10), "do-timestamp=true"}
}

// pictureArgs has gst-launch turn source into plain pictures of w×h. If they
// are not taken fast enough, older ones waiting in the queue are left out.
func pictureArgs(source []string, w, h int) []string {
	args := append([]string{"-q"}, source...)
	return append(args,
		"!", "queue", "leaky=downstream", "max-size-buffers=1", "max-size-bytes=0", "max-size-time=0",
		"!", "videoconvertscale", "add-borders=true",
		"!", fmt.Sprintf("video/x-raw,format=I420,width=%d,height=%d,pixel-aspect-ratio=1/1,colorimetry=bt601", w, h),
		"!", "fdsink", "fd="+strconv.Itoa(picturesFD), "sync=false")
}

// film encodes what source, a part of a GStreamer pipeline, shows. remote is
// the open file it may use.
func film(ctx context.Context, source []string, remote *os.File, w, h int, encoder string) (*Capture, error) {
	input := []string{"-f", "rawvideo", "-pix_fmt", "yuv420p", "-video_size", fmt.Sprintf("%dx%d", w, h), "-framerate", strconv.Itoa(FPS), "-i", "pipe:0"}
	return encode(ctx, input, encoder, func(ctx context.Context, out io.Writer) error {
		return gstPictures(ctx, source, remote, w, h, out)
	})
}

// gstPictures writes the pictures of source to out until ctx ends or there are
// no more. When it returns, GStreamer is gone.
func gstPictures(ctx context.Context, source []string, remote *os.File, w, h int, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, wr, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := gstCommand(ctx, "gst-launch-1.0", pictureArgs(source, w, h)...)
	said := &tail{}
	cmd.Stderr = said
	cmd.ExtraFiles = []*os.File{remote, wr}
	err = cmd.Start()
	_ = wr.Close()
	if err != nil {
		_ = r.Close()
		return fmt.Errorf("start GStreamer: %w", err)
	}
	err = pace(ctx, out, r, w*h*3/2)
	cancel()
	_ = cmd.Wait()
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: %s", ErrEnded, said.String())
	}
	return err
}
