package wa

import (
	"io"
	"net/http"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Count encrypted request bytes consumed by the HTTP transport. Counting
// reads of the original file would reach 100% before upload even starts.
type uploadTransport struct{ http.RoundTripper }

func (t uploadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if o := model.UploadFrom(req.Context()); o != nil && req.Method == http.MethodPost && req.ContentLength > 0 && req.Body != nil {
		r := req.Clone(req.Context())
		r.Body = &uploadBody{ReadCloser: req.Body, total: req.ContentLength, observer: o}
		req = r
	}
	return t.RoundTripper.RoundTrip(req)
}

type uploadBody struct {
	io.ReadCloser
	total, sent int64
	progress    int
	last        time.Time
	observer    model.UploadObserver
}

func (b *uploadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.sent += int64(n)
	pct := min(99, int(100*b.sent/b.total))
	if pct > b.progress && (pct == 99 || time.Since(b.last) >= 80*time.Millisecond) {
		b.last = time.Now()
		b.progress = pct
		b.observer.Progress(pct)
	}
	return n, err
}
