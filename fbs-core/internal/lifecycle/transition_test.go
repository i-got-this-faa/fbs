package lifecycle

import (
	"context"
	"io"
	"strings"
	"testing"
)

type disk struct{ copy string }

func (d *disk) Open(_ context.Context, p string) (io.ReadCloser, error) {
	data := "old"
	if p == "new" {
		data = d.copy
	}
	return io.NopCloser(strings.NewReader(data)), nil
}
func (d *disk) Stage(_ context.Context, _ string, r io.Reader) (string, error) {
	_, e := io.Copy(io.Discard, r)
	return "new", e
}

type publisher struct{ called, unchanged bool }

func (p *publisher) Swap(context.Context, Source, string, string) (bool, error) {
	p.called = true
	return p.unchanged, nil
}
func TestVerifiedGenerationSwap(t *testing.T) {
	for _, c := range []struct {
		copy                                  string
		unchanged, published, called, wantErr bool
	}{{"old", true, true, true, false}, {"old", false, false, true, false}, {"bad", true, false, false, true}, {"ol", true, false, false, true}} {
		p := &publisher{unchanged: c.unchanged}
		ok, err := Move(context.Background(), Source{Location: "original", Size: 3}, "STANDARD_IA", &disk{c.copy}, p)
		if ok != c.published || p.called != c.called || (err != nil) != c.wantErr {
			t.Fatalf("%+v: published=%v called=%v err=%v", c, ok, p.called, err)
		}
	}
}
