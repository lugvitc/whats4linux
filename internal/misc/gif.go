package misc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// AnimatedGIF reports whether r is a GIF of at least two frames. It walks
// the blocks up to the second frame and decodes no pixels.
func AnimatedGIF(r io.Reader) bool {
	br := bufio.NewReader(r)
	var screen [13]byte // signature, logical screen descriptor
	if _, err := io.ReadFull(br, screen[:]); err != nil || string(screen[:4]) != "GIF8" || !skipGIFColors(br, screen[10]) {
		return false
	}
	for frames := 0; ; {
		block, err := br.ReadByte()
		if err != nil {
			return false
		}
		switch block {
		case 0x21: // extension: its label
			if _, err := br.Discard(1); err != nil {
				return false
			}
		case 0x2c: // image
			if frames++; frames == 2 {
				return true
			}
			var desc [9]byte
			if _, err := io.ReadFull(br, desc[:]); err != nil || !skipGIFColors(br, desc[8]) {
				return false
			}
			if _, err := br.Discard(1); err != nil { // LZW code size
				return false
			}
		default: // the trailer, or garbage
			return false
		}
		for { // data sub-blocks, ended by an empty one
			n, err := br.ReadByte()
			if err != nil {
				return false
			}
			if n == 0 {
				break
			}
			if _, err := br.Discard(int(n)); err != nil {
				return false
			}
		}
	}
}

// skipGIFColors skips the colour table that flags announce.
func skipGIFColors(br *bufio.Reader, flags byte) bool {
	if flags&0x80 == 0 {
		return true
	}
	_, err := br.Discard(3 << (flags&7 + 1))
	return err == nil
}

// gifEncoders are FFmpeg's software H.264 encoders, the better one first.
// WhatsApp plays nothing else, and an FFmpeg built without x264 (Fedora's
// ffmpeg-free) would pick MPEG-4 Part 2 for an MP4 by itself.
var gifEncoders = []string{"libx264", "libopenh264"}

const (
	// gifMaxPixels bounds one decoded frame (4 bytes a pixel).
	gifMaxPixels = "50000000"

	// gifFilter: browsers show a delay of 1/100 s as 1/10 s, and GIFs rely
	// on that. The size is at most 1280 a side (any shape then fits a
	// phone's 1080p decoder) and even, as yuv420p needs, but never 0.
	gifFilter = "setpts='if(eq(N,0),0,PREV_OUTPTS+if(lte(PTS-PREV_INPTS,1),10,PTS-PREV_INPTS))'," +
		"scale='max(2,trunc(min(iw,iw*1280/max(iw,ih))/2)*2)':'max(2,trunc(min(ih,ih*1280/max(iw,ih))/2)*2)'," +
		"setsar=1"
)

// GIFToMP4 converts the GIF in src into an MP4 for WhatsApp's GIF playback
// at dst: H.264 in yuv420p, no audio, the index first so that the receiver
// can stream it, and the GIF's own frame timing. FFmpeg reads src as its
// standard input, so a file name can never be taken for a protocol or a
// pattern. Errors name no file.
func GIFToMP4(ctx context.Context, src *os.File, dst string) error {
	var err error
	for _, encoder := range gifEncoders {
		if _, serr := src.Seek(0, io.SeekStart); serr != nil {
			return errors.New("gif to mp4: the file cannot be read again")
		}
		cmd := FFmpegCommand(ctx,
			"-nostdin", "-loglevel", "quiet", "-y", "-abort_on", "empty_output",
			"-max_pixels", gifMaxPixels, "-protocol_whitelist", "fd", "-f", "gif", "-fd", "0", "-i", "fd:",
			"-map", "0:v:0", "-an", "-vf", gifFilter,
			// The GIF's own clock (a guessed frame rate drops frames); with
			// B-frames the last frame would lose its delay.
			"-fps_mode", "vfr", "-enc_time_base", "1/100", "-c:v", encoder, "-bf", "0", "-pix_fmt", "yuv420p",
			"-movflags", "+faststart", "-f", "mp4", dst,
		)
		cmd.Stdin = src
		if err = cmd.Run(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("gif to mp4: %w", err)
}
