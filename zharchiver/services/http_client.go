package services

import (
	"bytes"
	"crypto/tls"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"time"
)

var (
	defaultTransport = &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	insecureTransport = &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
	}

	tgShortClient       = &http.Client{Timeout: 15 * time.Second, Transport: insecureTransport}
	tgPollClient        = &http.Client{Timeout: 35 * time.Second, Transport: insecureTransport}
	tgDownloadClient    = &http.Client{Timeout: 60 * time.Second, Transport: insecureTransport}
	tgUploadClient      = &http.Client{Timeout: 15 * time.Minute, Transport: insecureTransport}
	aiClient            = &http.Client{Timeout: 60 * time.Second, Transport: insecureTransport}
	mediaDownloadClient = &http.Client{Timeout: 60 * time.Second, Transport: defaultTransport}
)

// StreamingMultipart builds a multipart/form-data body backed by open *os.File
// readers so large files can be streamed over HTTP without buffering into RAM.
type StreamingMultipart struct {
	cur       bytes.Buffer
	mw        *multipart.Writer
	readers   []io.Reader
	files     []*os.File
	totalSize int64
}

func NewStreamingMultipart() *StreamingMultipart {
	sm := &StreamingMultipart{}
	sm.mw = multipart.NewWriter(sm)
	return sm
}

func (s *StreamingMultipart) Write(p []byte) (int, error) {
	return s.cur.Write(p)
}

func (s *StreamingMultipart) flushBuffer() {
	if s.cur.Len() == 0 {
		return
	}
	b := make([]byte, s.cur.Len())
	copy(b, s.cur.Bytes())
	s.cur.Reset()
	s.readers = append(s.readers, bytes.NewReader(b))
	s.totalSize += int64(len(b))
}

func (s *StreamingMultipart) WriteField(fieldname, value string) error {
	return s.mw.WriteField(fieldname, value)
}

func (s *StreamingMultipart) AddFile(fieldname, filename, localPath string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}

	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}

	if _, err := s.mw.CreateFormFile(fieldname, filename); err != nil {
		f.Close()
		return err
	}

	s.flushBuffer()
	s.readers = append(s.readers, f)
	s.files = append(s.files, f)
	s.totalSize += info.Size()
	return nil
}

func (s *StreamingMultipart) Finish() (io.Reader, string, int64, error) {
	if err := s.mw.Close(); err != nil {
		return nil, "", 0, err
	}
	s.flushBuffer()
	return io.MultiReader(s.readers...), s.mw.FormDataContentType(), s.totalSize, nil
}

func (s *StreamingMultipart) Close() error {
	var firstErr error
	for _, f := range s.files {
		if err := f.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.files = nil
	return firstErr
}
