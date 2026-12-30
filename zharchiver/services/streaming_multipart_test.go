package services

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamingMultipartSingleFile(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "backup.zip")
	payload := bytes.Repeat([]byte("zharchiver-backup-payload-"), 2048)
	if err := os.WriteFile(filePath, payload, 0644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	var gotChatID string
	var gotFilename string
	var gotFileBytes []byte
	var gotContentLength int64
	var gotBodyLen int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentLength = r.ContentLength
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotBodyLen = int64(len(rawBody))

		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			t.Errorf("parse multipart form: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotChatID = r.FormValue("chat_id")
		f, fh, err := r.FormFile("document")
		if err != nil {
			t.Errorf("form file: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer f.Close()
		gotFilename = fh.Filename
		gotFileBytes, err = io.ReadAll(f)
		if err != nil {
			t.Errorf("read uploaded file: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	sm := NewStreamingMultipart()
	if err := sm.WriteField("chat_id", "123456"); err != nil {
		t.Fatalf("WriteField: %v", err)
	}
	if err := sm.AddFile("document", "zharchiver_backup.zip", filePath); err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	bodyReader, contentType, contentLength, err := sm.Finish()
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	req, err := http.NewRequest("POST", srv.URL, bodyReader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)

	resp, err := srv.Client().Do(req)
	if err != nil {
		_ = sm.Close()
		t.Fatalf("Do: %v", err)
	}
	resp.Body.Close()

	if err := sm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(sm.files) != 0 {
		t.Fatalf("expected sm.files to be cleared after Close, got %d", len(sm.files))
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
	if gotContentLength != contentLength || gotBodyLen != contentLength {
		t.Fatalf("Content-Length mismatch: header=%d body=%d computed=%d", gotContentLength, gotBodyLen, contentLength)
	}
	if gotChatID != "123456" {
		t.Fatalf("chat_id = %q, want %q", gotChatID, "123456")
	}
	if gotFilename != "zharchiver_backup.zip" {
		t.Fatalf("filename = %q, want %q", gotFilename, "zharchiver_backup.zip")
	}
	if !bytes.Equal(gotFileBytes, payload) {
		t.Fatalf("uploaded file bytes mismatch (got %d bytes, want %d)", len(gotFileBytes), len(payload))
	}
}

func TestStreamingMultipartMultiFile(t *testing.T) {
	tmpDir := t.TempDir()
	file1Path := filepath.Join(tmpDir, "img_1.jpg")
	file2Path := filepath.Join(tmpDir, "img_2.png")
	data1 := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0}, 512)
	data2 := bytes.Repeat([]byte{0x89, 0x50, 0x4E, 0x47}, 768)

	if err := os.WriteFile(file1Path, data1, 0644); err != nil {
		t.Fatalf("write file1: %v", err)
	}
	if err := os.WriteFile(file2Path, data2, 0644); err != nil {
		t.Fatalf("write file2: %v", err)
	}

	mediaJSON := `[{"type":"photo","media":"attach://media0"},{"type":"photo","media":"attach://media1"}]`

	var gotMedia string
	var gotFiles = make(map[string][]byte)
	var gotContentLength int64
	var gotBodyLen int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentLength = r.ContentLength
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotBodyLen = int64(len(rawBody))

		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			t.Errorf("parse multipart form: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotMedia = r.FormValue("media")
		for _, key := range []string{"media0", "media1"} {
			f, _, err := r.FormFile(key)
			if err != nil {
				t.Errorf("form file %s: %v", key, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				t.Errorf("read %s: %v", key, err)
			}
			gotFiles[key] = b
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	sm := NewStreamingMultipart()
	defer sm.Close()

	if err := sm.WriteField("chat_id", "999"); err != nil {
		t.Fatalf("WriteField chat_id: %v", err)
	}
	if err := sm.AddFile("media0", "img_1.jpg", file1Path); err != nil {
		t.Fatalf("AddFile media0: %v", err)
	}
	if err := sm.AddFile("media1", "img_2.png", file2Path); err != nil {
		t.Fatalf("AddFile media1: %v", err)
	}
	if err := sm.WriteField("media", mediaJSON); err != nil {
		t.Fatalf("WriteField media: %v", err)
	}
	bodyReader, contentType, contentLength, err := sm.Finish()
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	req, err := http.NewRequest("POST", srv.URL, bodyReader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
	if gotContentLength != contentLength || gotBodyLen != contentLength {
		t.Fatalf("Content-Length mismatch: header=%d body=%d computed=%d", gotContentLength, gotBodyLen, contentLength)
	}
	if gotMedia != mediaJSON {
		t.Fatalf("media = %q, want %q", gotMedia, mediaJSON)
	}
	if !bytes.Equal(gotFiles["media0"], data1) {
		t.Fatalf("media0 mismatch")
	}
	if !bytes.Equal(gotFiles["media1"], data2) {
		t.Fatalf("media1 mismatch")
	}
}
