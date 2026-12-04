package fdk_test

import (
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"testing/iotest"
	"time"

	fdk "github.com/CrowdStrike/foundry-fn-go"
)

func TestCompressGzip(t *testing.T) {
	f := fdk.CompressGzip(fdk.File{
		ContentType: "text/yaml",
		Encoding:    "",
	})
	fdk.EqualVals(t, "text/yaml", f.ContentType)
	fdk.EqualVals(t, "gzip", f.Encoding)

	f = fdk.CompressGzip(fdk.File{
		ContentType: "application/json",
		Encoding:    "gzip",
	})
	fdk.EqualVals(t, "application/json", f.ContentType)
	fdk.EqualVals(t, "gzip", f.Encoding)

	f = fdk.CompressGzip(fdk.File{
		ContentType: "text/plain",
		Encoding:    "deflate",
	})
	fdk.EqualVals(t, "text/plain", f.ContentType)
	fdk.EqualVals(t, "deflate, gzip", f.Encoding)

	f = fdk.CompressGzip(fdk.File{
		ContentType: "text/plain",
		Encoding:    "gzip, deflate",
	})
	fdk.EqualVals(t, "text/plain", f.ContentType)
	fdk.EqualVals(t, "gzip, deflate", f.Encoding)

	f = fdk.CompressGzip(fdk.File{
		ContentType: "application/octet-stream",
		Encoding:    "kstd, deflate",
	})
	fdk.EqualVals(t, "application/octet-stream", f.ContentType)
	fdk.EqualVals(t, "kstd, deflate, gzip", f.Encoding)
}

func TestCompressGzipClose(t *testing.T) {
	newContents := func() io.ReadCloser {
		return fdk.CompressGzip(fdk.File{
			Contents: io.NopCloser(io.LimitReader(rand.Reader, 16<<20)),
		}).Contents
	}

	t.Run("without reading should return", func(t *testing.T) {
		mustCloseWithin(t, newContents())
	})

	t.Run("after a partial read should return", func(t *testing.T) {
		rc := newContents()
		if _, err := rc.Read(make([]byte, 1024)); err != nil {
			t.Fatal(err)
		}
		mustCloseWithin(t, rc)
	})

	t.Run("after a failed destination write should return", func(t *testing.T) {
		rc := newContents()
		_, err := io.Copy(&failingWriter{limit: 64 << 10}, rc)
		if err == nil {
			t.Fatal("expected write error")
		}
		mustCloseWithin(t, rc)
	})

	t.Run("source read error should surface to the reader", func(t *testing.T) {
		wantErr := errors.New("source failed")
		rc := fdk.CompressGzip(fdk.File{
			Contents: io.NopCloser(io.MultiReader(io.LimitReader(rand.Reader, 64<<10), iotest.ErrReader(wantErr))),
		}).Contents
		if _, err := io.ReadAll(rc); !errors.Is(err, wantErr) {
			t.Fatalf("want read error %v, got %v", wantErr, err)
		}
	})

	t.Run("while blocked on a source read should return", func(t *testing.T) {
		pr, pw := io.Pipe()
		defer func() { _ = pw.Close() }()
		rc := fdk.CompressGzip(fdk.File{Contents: pr}).Contents
		go func() { _, _ = rc.Read(make([]byte, 1)) }()
		time.Sleep(50 * time.Millisecond)
		mustCloseWithin(t, rc)
	})

	t.Run("called twice should return", func(t *testing.T) {
		rc := newContents()
		mustCloseWithin(t, rc)
		mustCloseWithin(t, rc)
	})
}

func mustCloseWithin(t *testing.T, c io.Closer) {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- c.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unexpected close error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return within 5s")
	}
}

type failingWriter struct {
	n, limit int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	if w.n > w.limit {
		return 0, errors.New("write failed")
	}
	return len(p), nil
}
