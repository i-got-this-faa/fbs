package gdrive

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

type waitingBody struct{ ctx context.Context }

func (b waitingBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}
func (waitingBody) Close() error { return nil }

func TestMediaStreamTimesOutStalledUpstream(t *testing.T) {
	for _, stage := range []string{"headers", "body"} {
		t.Run(stage, func(t *testing.T) {
			client := testClient(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.String() == tokenEndpoint {
					return verifyRefresh(t, req), nil
				}
				if stage == "headers" {
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				return &http.Response{StatusCode: http.StatusOK, ContentLength: 8, Body: waitingBody{req.Context()}}, nil
			})
			stream := &mediaStream{ctx: t.Context(), client: client, uri: driveAPI + "/file_1/revisions/rev_1?alt=media", size: 8, idleLimit: 50 * time.Millisecond}
			defer stream.Close()
			_, err := stream.Read(make([]byte, 8))
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("stalled %s: got %v, want deadline exceeded", stage, err)
			}
			if stage == "body" {
				if _, err := stream.Read(make([]byte, 8)); !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("timed out body was not closed: %v", err)
				}
			}
		})
	}
}
