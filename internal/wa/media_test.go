package wa

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadIsCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/declared" {
			w.Header().Set("Content-Length", "2000000000")
		}
		b := make([]byte, 1<<20)
		for range 70 {
			_, _ = w.Write(b)
		}
	}))
	defer srv.Close()
	c := &http.Client{Transport: cappedMedia{http.DefaultTransport}}
	get := func(ctx context.Context, path string) (int, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+path, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return len(b), err
	}
	media := context.WithValue(context.Background(), capKey{}, true)
	for path, most := range map[string]int{"/declared": 0, "/endless": maxMediaBytes + 1024} {
		n, err := get(media, path)
		if _, ok := errors.AsType[*http.MaxBytesError](err); !ok || n > most {
			t.Errorf("%s: leu %d bytes, erro %v", path, n, err)
		}
	}
	if n, err := get(context.Background(), "/endless"); err != nil || n != 70<<20 {
		t.Errorf("o histórico não tem limite: leu %d, erro %v", n, err)
	}
}
