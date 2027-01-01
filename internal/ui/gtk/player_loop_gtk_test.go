// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
)

// A sound in a loop starts again at each end: with GTK 4.24's own loop a call
// rang once.
func TestMediaStreamLoops(t *testing.T) {
	st := newSoundTest(t)
	for name, path := range map[string]string{
		"WAV":              st.file("a.wav", synthTone(soundIncomingSoft)),
		"MP3 with its tag": st.file("a.mp3", append(id3Tag(300, false), silentMP3(10)...)),
	} {
		s := newMediaStream(path, true, true)
		ends, was := 0, false
		s.OnChange(func() {})
		s.Play()
		st.until(name+" plays once", func() bool {
			if now := s.mf.Ended(); now != was {
				if was = now; now {
					ends++
				}
			}
			return ends >= 3
		})
		s.loop = false
		st.until(name+" does not end", s.Ended)
		if s.Error() != nil {
			t.Error(name, s.Error())
		}
		s.Release()
	}
}

// Files with tags play; GTK 4.24 with GStreamer 1.28 ended the process.
func TestTaggedSoundsPlay(t *testing.T) {
	st := newSoundTest(t)
	mp3 := silentMP3(20)
	for name, data := range map[string][]byte{
		"untagged": mp3,
		"ID3v2":    append(id3Tag(3000, false), mp3...),
		"ID3v1":    append(silentMP3(20), id3v1Tag()...),
		"APE":      append(silentMP3(20), apeTag(50, true)...),
	} {
		s := newMediaStream(st.file("a.mp3", data), true, false)
		s.Play()
		st.until(name, func() bool { return s.Ended() || s.Error() != nil })
		if s.Error() != nil || s.mf.Duration() < 400_000 || s.mf.Duration() > 700_000 {
			t.Errorf("%s: %v, %d µs", name, s.Error(), s.mf.Duration())
		}
		s.Release()
	}
}
