package wa

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

type observedUpload []int

func (o *observedUpload) Progress(p int)        { *o = append(*o, p) }
func (o *observedUpload) BeginSend(string) bool { return true }
func (o *observedUpload) Fail(error)            {}

type readRequest func(*http.Request) (*http.Response, error)

func (f readRequest) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUploadProgressCountsOnlyRequestBody(t *testing.T) {
	var progress observedUpload
	ctx := model.WithUpload(context.Background(), &progress)
	tr := uploadTransport{readRequest(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		_, err := io.ReadFull(r.Body, make([]byte, 3))
		if err != nil {
			t.Fatal(err)
		}
		if r.Method == "POST" && (len(progress) != 1 || progress[0] != 30) {
			t.Fatalf("first read %v", progress)
		}
		_, err = io.Copy(io.Discard, r.Body)
		return nil, err
	})}
	for _, method := range []string{"GET", "POST"} {
		req, err := http.NewRequestWithContext(ctx, method, "https://example.invalid/upload", strings.NewReader("1234567890"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tr.RoundTrip(req); err != nil {
			t.Fatal(err)
		}
		if method == "GET" && len(progress) != 0 {
			t.Fatal("counted a download")
		}
	}
	if len(progress) != 2 || progress[1] != 99 {
		t.Fatalf("until confirmed: %v", progress)
	}
}
