package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Link is a direct, usually short-lived, URL to a media file.
type Link struct {
	URL         string
	Headers     map[string]string
	Size        int64     // in bytes, 0 if unknown
	AvailableAt time.Time // the server may refuse requests before this
	Segmented   bool      // a list of short pieces (HLS or DASH)
}

const (
	rangeChunk    = 1 << 20 // about a minute of audio
	rangeAttempts = 5
	rangeTimeout  = 20 * time.Second
	rangeBackoff  = 250 * time.Millisecond
)

// Refresh replaces a link the server no longer accepts. attempt counts the
// tries for the same part of the file, starting at 1.
type Refresh func(ctx context.Context, attempt int) (Link, error)

// Ranged reads a file in chunks with HTTP range requests. Chunks avoid holding
// a connection open for the length of a song, and let a failed request resume
// at the same byte with a fresh link. The next chunk is downloaded while the
// current one is played, which leaves time to recover unnoticed.
type Ranged struct {
	ctx     context.Context
	cancel  context.CancelFunc
	client  *http.Client
	refresh Refresh
	backoff time.Duration
	chunks  chan chunk

	// Owned by the download goroutine.
	link Link
	pos  int64

	// Owned by the reader.
	buf []byte
	err error
}

type chunk struct {
	buf []byte
	err error
}

// NewRanged starts downloading link, whose Size must be known, at offset.
func NewRanged(client *http.Client, link Link, offset int64, refresh Refresh) *Ranged {
	return newRanged(client, link, offset, refresh, rangeBackoff)
}

func newRanged(client *http.Client, link Link, offset int64, refresh Refresh, backoff time.Duration) *Ranged {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Ranged{
		ctx: ctx, cancel: cancel, client: client, refresh: refresh, backoff: backoff,
		chunks: make(chan chunk), link: link, pos: offset,
	}
	go r.download()
	return r
}

// Close aborts any request in progress.
func (r *Ranged) Close() error {
	r.cancel()
	return nil
}

func (r *Ranged) Read(p []byte) (int, error) {
	if len(r.buf) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		select {
		case c := <-r.chunks:
			r.buf, r.err = c.buf, c.err
		case <-r.ctx.Done():
			r.err = r.ctx.Err()
		}
		if r.err != nil {
			return 0, r.err
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *Ranged) download() {
	for {
		var c chunk
		if r.pos >= r.link.Size {
			c.err = io.EOF
		} else {
			c.buf, c.err = r.next()
		}
		select {
		case r.chunks <- c:
		case <-r.ctx.Done():
			return
		}
		if c.err != nil {
			return
		}
	}
}

// statusError is an unexpected HTTP status.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("audio: server returned HTTP %d", int(e)) }

// next downloads the next chunk, retrying with a fresh link when refused.
func (r *Ranged) next() ([]byte, error) {
	var last error
	for attempt := range rangeAttempts {
		if attempt > 0 {
			if err := sleep(r.ctx, r.backoff<<(attempt-1)); err != nil {
				return nil, err
			}
			// A refusal means the link is bad. Other errors get one plain retry first.
			var status statusError
			if errors.As(last, &status) || attempt > 1 {
				if err := r.renew(attempt); err != nil {
					last = err
					continue
				}
			}
		}
		buf, err := r.fetch()
		if err == nil {
			r.pos += int64(len(buf))
			return buf, nil
		}
		if r.ctx.Err() != nil {
			return nil, r.ctx.Err()
		}
		last = err
	}
	return nil, fmt.Errorf("download failed at byte %d of %d: %w", r.pos, r.link.Size, last)
}

func (r *Ranged) renew(attempt int) error {
	link, err := r.refresh(r.ctx, attempt)
	if err != nil {
		return fmt.Errorf("renewing link: %w", err)
	}
	if link.Size != r.link.Size {
		return fmt.Errorf("renewed link is a different file (%d bytes, want %d)", link.Size, r.link.Size)
	}
	r.link = link
	return nil
}

func (r *Ranged) fetch() ([]byte, error) {
	if err := sleep(r.ctx, time.Until(r.link.AvailableAt)); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.ctx, rangeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.link.URL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range r.link.Headers {
		req.Header.Set(k, v)
	}
	end := min(r.pos+rangeChunk, r.link.Size)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r.pos, end-1))

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return nil, statusError(resp.StatusCode)
	}
	buf := make([]byte, end-r.pos)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		return nil, noEOF(err)
	}
	return buf, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
