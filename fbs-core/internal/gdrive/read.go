package gdrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// Open checks the indexed object before returning a seekable stream. Only
// actual reads open a media request, and seeking never stages the file locally.
func (c *Client) Open(ctx context.Context, id string, size int64, md5 string) (io.ReadSeekCloser, error) {
	file, err := c.GetFile(ctx, id)
	if err != nil {
		return nil, err
	}
	if file.Size != size || !strings.EqualFold(file.MD5, md5) {
		return nil, errors.New("stored Google Drive file differs from the indexed object")
	}
	if !IsFileID(file.RevisionID) {
		return nil, errors.New("missing verified Google Drive file revision")
	}
	uri := driveAPI + "/" + id + "/revisions/" + file.RevisionID + "?alt=media"
	return &mediaStream{ctx: ctx, client: c, uri: uri, size: size, idleLimit: requestLimit}, nil
}

type mediaStream struct {
	ctx       context.Context
	client    *Client
	uri       string
	idleLimit time.Duration
	size      int64
	position  int64
	body      io.ReadCloser
	cancel    context.CancelFunc
	closed    bool
}

func (s *mediaStream) Read(buffer []byte) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if len(buffer) == 0 {
		return 0, nil
	}
	if s.position >= s.size {
		return 0, io.EOF
	}
	if s.body == nil {
		body, err := s.openRange()
		if err != nil {
			return 0, err
		}
		s.body = body
	}
	if left := s.size - s.position; int64(len(buffer)) > left {
		buffer = buffer[:left]
	}
	// The timeout applies only while waiting for upstream bytes, not while the
	// downstream client consumes them or across the full transfer.
	timer := time.AfterFunc(s.idleLimit, s.cancel)
	n, err := s.body.Read(buffer)
	if !timer.Stop() {
		_ = s.closeBody()
		s.closed = true
		return n, context.DeadlineExceeded
	}
	s.position += int64(n)
	if err == io.EOF && s.position < s.size {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func (s *mediaStream) Seek(offset int64, whence int) (int64, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = s.position
	case io.SeekEnd:
		base = s.size
	default:
		return 0, errors.New("invalid Google Drive seek origin")
	}
	if offset < -base || offset > math.MaxInt64-base {
		return 0, errors.New("invalid Google Drive seek position")
	}
	position := base + offset
	if position != s.position {
		if err := s.closeBody(); err != nil {
			return 0, err
		}
		s.position = position
	}
	return s.position, nil
}

func (s *mediaStream) Close() error {
	s.closed = true
	return s.closeBody()
}

func (s *mediaStream) closeBody() error {
	if s.body == nil {
		return nil
	}
	body := s.body
	s.body = nil
	s.cancel()
	s.cancel = nil
	return body.Close()
}

func (s *mediaStream) openRange() (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(s.ctx)
	ok := false
	defer func() {
		if !ok {
			cancel()
		}
	}()
	timer := time.AfterFunc(s.idleLimit, cancel)
	defer timer.Stop()
	req, err := s.client.driveRequest(ctx, http.MethodGet, s.uri, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	wantStatus := http.StatusOK
	if s.position != 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", s.position))
		wantStatus = http.StatusPartialContent
	}
	res, err := s.client.do(req)
	if !timer.Stop() {
		if res != nil {
			res.Body.Close()
		}
		return nil, context.DeadlineExceeded
	}
	if err != nil {
		return nil, err
	}
	if res.StatusCode != wantStatus {
		res.Body.Close()
		return nil, statusError(res.StatusCode)
	}
	if s.position != 0 && res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", s.position, s.size-1, s.size) {
		res.Body.Close()
		return nil, errors.New("unexpected media range from Google Drive")
	}
	if res.ContentLength >= 0 && res.ContentLength != s.size-s.position {
		res.Body.Close()
		return nil, errors.New("unexpected media length from Google Drive")
	}
	ok = true
	s.cancel = cancel
	return res.Body, nil
}
