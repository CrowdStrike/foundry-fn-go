package fdk

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var initMime = func() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = mime.AddExtensionType(".xml", "application/xml")
			_ = mime.AddExtensionType(".jsonld", "application/ld+json")
			_ = mime.AddExtensionType(".jsonnet", "application/jsonnet")
			_ = mime.AddExtensionType(".yaml", "text/yaml")
			_ = mime.AddExtensionType(".yml", "text/yaml")
		})
	}
}()

const contentTypeOctetStream = "application/octet-stream"

var nowFn = time.Now

// File represents a response that is a response body. The runner is in charge
// of getting the contents to the destination. The metadata will be received. One
// note, we call NormalizeFile on the File's in the Runner's that execute the handler.
// Testing through the Run function will illustrate this.
type File struct {
	ContentType string        `json:"content_type"`
	Encoding    string        `json:"encoding"`
	Filename    string        `json:"filename"`
	Contents    io.ReadCloser `json:"-"`
}

// MarshalJSON marshals the file metadata.
func (f File) MarshalJSON() ([]byte, error) {
	type alias File
	return json.Marshal(alias(f))
}

// NormalizeFile normalizes a file so that all fields are set with sane defaults.
func NormalizeFile(f File) File {
	if f.ContentType == "" {
		f.ContentType = normalizeContentType(f.Filename)
	}
	if f.Encoding == "" {
		f.Encoding = normalizeEncoding(f.Filename)
	}
	if f.Filename == "" {
		f.Filename = normalizeFilename(f.ContentType, f.Encoding, nowFn())
	}
	return f
}

// CompressGzip compresses a files contents with gzip compression.
func CompressGzip(file File) File {
	switch {
	case file.Encoding == "":
		file.Encoding = "gzip"
	case file.Encoding != "" && !strings.Contains(file.Encoding, "gzip"):
		file.Encoding += ", gzip"
	}
	file.Contents = newCompressorGzip(file.Contents)
	return file
}

type compressorGzip struct {
	rc io.ReadCloser
	pr *io.PipeReader
	pw *io.PipeWriter
	gw *gzip.Writer

	started atomic.Int32
	// done is closed once compressInput has returned (or will never run);
	// copyErr is only safe to read after that.
	done    chan struct{}
	copyErr error
}

// errCompressorClosed unblocks compressInput when Close is called before the
// compressed stream has been fully read.
var errCompressorClosed = errors.New("gzip compressor closed")

func newCompressorGzip(rc io.ReadCloser) *compressorGzip {
	pr, pw := io.Pipe()
	return &compressorGzip{
		rc:   rc,
		pw:   pw,
		pr:   pr,
		gw:   gzip.NewWriter(pw),
		done: make(chan struct{}),
	}
}

func (c *compressorGzip) Read(p []byte) (int, error) {
	if c.started.CompareAndSwap(0, 1) {
		go c.compressInput()
	}
	return c.pr.Read(p)
}

func (c *compressorGzip) compressInput() {
	defer close(c.done)
	// On a copy error, skip writing the gzip footer and hand the error to the
	// reader so a truncated stream never looks like a clean EOF.
	_, err := io.Copy(c.gw, c.rc)
	if err == nil {
		err = c.gw.Close()
	}
	c.copyErr = err
	_ = c.pw.CloseWithError(err)
}

func (c *compressorGzip) Close() error {
	var finished bool
	select {
	case <-c.done:
		finished = true
	default:
	}

	// Closing pr fails pending/future pipe writes and closing rc unblocks a
	// pending source read, so compressInput always returns and only it ever
	// touches gw and pw.
	_ = c.pr.CloseWithError(errCompressorClosed)
	rcErr := c.rc.Close()

	if c.started.CompareAndSwap(0, 1) {
		close(c.done)
	}
	<-c.done

	// A copy error caused by this Close aborting the stream is expected.
	if !finished {
		return rcErr
	}
	return errors.Join(c.copyErr, rcErr)
}

func normalizeContentType(filename string) string {
	initMime()
	parts := strings.Split(filepath.Base(filename), ".")
	if len(parts) < 2 {
		return contentTypeOctetStream
	}
	for _, ext := range parts[1:] {
		if ct := mime.TypeByExtension("." + ext); ct != "" {
			return ct
		}
	}
	return contentTypeOctetStream
}

func normalizeEncoding(filename string) string {
	parts := strings.SplitN(filepath.Base(filename), ".", 2)
	if len(parts) == 1 {
		return ""
	}

	mapping := map[string]string{
		"br":  "brotli",
		"gz":  "gzip",
		"zst": "zstd",
	}
	var out []string
	for _, part := range strings.Split(parts[1], ".") {
		if encoding, ok := mapping[part]; ok {
			out = append(out, encoding)
		}
	}
	return strings.Join(out, ", ")
}

var compressionToExt = map[string]string{
	"brotli": "br",
	"gzip":   "gz",
	"zstd":   "zst",
}

func normalizeFilename(contentType, encoding string, now time.Time) string {
	filename := "upload_" + now.Format(time.RFC3339)
	if encoding != "" {
		var converted []string
		for _, enc := range strings.Split(strings.ReplaceAll(encoding, " ", ""), ",") {
			if ext := compressionToExt[enc]; ext != "" {
				converted = append(converted, ext)
			}
		}
		if len(converted) > 0 {
			encoding = "." + strings.Join(converted, ".")
		}
	}

	var ctExt string
	if contentType != contentTypeOctetStream {
		initMime()
		exts, _ := mime.ExtensionsByType(contentType)
		if len(exts) > 0 {
			ctExt = exts[0]
		}
	}
	return filename + ctExt + encoding
}
