package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func createTestServer(t *testing.T) *Server {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("Failed to init test DB: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return NewServer(db)
}

func TestHandleUploadMultipartPNG(t *testing.T) {
	srv := createTestServer(t)

	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fw, err := w.CreateFormFile("file", "screenshot.png")
	if err != nil {
		t.Fatalf("CreateFormFile error: %v", err)
	}
	// Fake PNG header
	_, _ = fw.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	w.Close()

	req := httptest.NewRequest("POST", "/v1/uploads?host=local", &b)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()

	srv.Mux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	var res UploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("Failed to parse JSON response: %v", err)
	}

	if res.Status != "ok" {
		t.Errorf("Expected status 'ok', got %q", res.Status)
	}
	if !strings.HasSuffix(res.Path, ".png") {
		t.Errorf("Expected .png extension, got path %q", res.Path)
	}
	if _, err := os.Stat(res.Path); os.IsNotExist(err) {
		t.Errorf("Uploaded file does not exist on disk: %s", res.Path)
	}
	defer os.Remove(res.Path)
}

func TestHandleUploadRawBinaryBMP(t *testing.T) {
	srv := createTestServer(t)

	// Fake BMP data
	bmpData := []byte("BM\x00\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00")
	req := httptest.NewRequest("POST", "/v1/uploads?filename=graphic.bmp&host=local", bytes.NewReader(bmpData))
	req.Header.Set("Content-Type", "image/bmp")
	rec := httptest.NewRecorder()

	srv.Mux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	var res UploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("Failed to parse JSON response: %v", err)
	}

	if !strings.HasSuffix(res.Filename, ".bmp") {
		t.Errorf("Expected .bmp extension, got %q", res.Filename)
	}
	if _, err := os.Stat(res.Path); os.IsNotExist(err) {
		t.Errorf("Uploaded file does not exist on disk: %s", res.Path)
	}
	defer os.Remove(res.Path)
}

func TestHandleUploadPDF(t *testing.T) {
	srv := createTestServer(t)

	pdfData := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF")
	req := httptest.NewRequest("POST", "/v1/uploads?filename=spec.pdf&host=local", bytes.NewReader(pdfData))
	req.Header.Set("Content-Type", "application/pdf")
	rec := httptest.NewRecorder()

	srv.Mux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	var res UploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("Failed to parse JSON response: %v", err)
	}

	if !strings.HasSuffix(res.Filename, ".pdf") {
		t.Errorf("Expected .pdf extension, got %q", res.Filename)
	}
	defer os.Remove(res.Path)
}

func TestHandleUploadTextAndDataFiles(t *testing.T) {
	srv := createTestServer(t)

	// Test .txt upload
	txtData := []byte("error log trace content")
	reqTxt := httptest.NewRequest("POST", "/v1/uploads?filename=trace.txt&host=local", bytes.NewReader(txtData))
	reqTxt.Header.Set("Content-Type", "text/plain")
	recTxt := httptest.NewRecorder()
	srv.Mux().ServeHTTP(recTxt, reqTxt)
	if recTxt.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for txt upload, got %d: %s", recTxt.Code, recTxt.Body.String())
	}
	var resTxt UploadResponse
	if err := json.Unmarshal(recTxt.Body.Bytes(), &resTxt); err != nil {
		t.Fatalf("Failed to parse txt upload JSON: %v", err)
	}
	if !strings.HasSuffix(resTxt.Filename, ".txt") {
		t.Errorf("Expected .txt extension, got %q", resTxt.Filename)
	}
	defer os.Remove(resTxt.Path)

	// Test .json upload
	jsonData := []byte(`{"key": "value"}`)
	reqJSON := httptest.NewRequest("POST", "/v1/uploads?filename=config.json&host=local", bytes.NewReader(jsonData))
	reqJSON.Header.Set("Content-Type", "application/json")
	recJSON := httptest.NewRecorder()
	srv.Mux().ServeHTTP(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for json upload, got %d: %s", recJSON.Code, recJSON.Body.String())
	}
	var resJSON UploadResponse
	if err := json.Unmarshal(recJSON.Body.Bytes(), &resJSON); err != nil {
		t.Fatalf("Failed to parse json upload JSON: %v", err)
	}
	if !strings.HasSuffix(resJSON.Filename, ".json") {
		t.Errorf("Expected .json extension, got %q", resJSON.Filename)
	}
	defer os.Remove(resJSON.Path)
}

func TestHandleUploadHTMLAndXMLFiles(t *testing.T) {
	srv := createTestServer(t)

	cases := []struct {
		name        string
		filename    string
		contentType string
		body        []byte
		wantExt     string
	}{
		{
			name:        "html by filename",
			filename:    "report.html",
			contentType: "application/octet-stream",
			body:        []byte("<html><body>hello</body></html>"),
			wantExt:     ".html",
		},
		{
			name:        "htm by filename",
			filename:    "index.htm",
			contentType: "text/html; charset=utf-8",
			body:        []byte("<h1>hi</h1>"),
			wantExt:     ".htm",
		},
		{
			name:        "html by content-type without filename",
			filename:    "",
			contentType: "text/html; charset=utf-8",
			body:        []byte("<p>pasted</p>"),
			wantExt:     ".html",
		},
		{
			name:        "xml by filename",
			filename:    "pom.xml",
			contentType: "application/octet-stream",
			body:        []byte("<project><name>ackbar</name></project>"),
			wantExt:     ".xml",
		},
		{
			name:        "xml by application/xml content-type without filename",
			filename:    "",
			contentType: "application/xml; charset=utf-8",
			body:        []byte("<root/>"),
			wantExt:     ".xml",
		},
		{
			name:        "xml by text/xml content-type without filename",
			filename:    "",
			contentType: "text/xml",
			body:        []byte("<root/>"),
			wantExt:     ".xml",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := "/v1/uploads?host=local"
			if tc.filename != "" {
				target += "&filename=" + tc.filename
			}
			req := httptest.NewRequest("POST", target, bytes.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			srv.Mux().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
			}
			var res UploadResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("Failed to parse upload JSON: %v", err)
			}
			defer os.Remove(res.Path)
			if !strings.HasSuffix(res.Filename, tc.wantExt) {
				t.Errorf("Expected suffix %q, got filename %q", tc.wantExt, res.Filename)
			}
			if !strings.HasSuffix(res.Path, tc.wantExt) {
				t.Errorf("Expected suffix %q, got path %q", tc.wantExt, res.Path)
			}
		})
	}
}

func TestHandleUploadMultipartExtensionlessPartContentType(t *testing.T) {
	srv := createTestServer(t)

	for _, tc := range []struct {
		name     string
		partMIME string
		wantExt  string
	}{
		{name: "html part", partMIME: "text/html; charset=utf-8", wantExt: ".html"},
		{name: "text/xml part", partMIME: "text/xml", wantExt: ".xml"},
		{name: "application/xml part", partMIME: "application/xml; charset=utf-8", wantExt: ".xml"},
		{name: "json part", partMIME: "application/json", wantExt: ".json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			w := multipart.NewWriter(&b)
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="blob"`))
			h.Set("Content-Type", tc.partMIME)
			fw, err := w.CreatePart(h)
			if err != nil {
				t.Fatalf("CreatePart error: %v", err)
			}
			_, _ = fw.Write([]byte("<data/>"))
			w.Close()

			req := httptest.NewRequest("POST", "/v1/uploads?host=local", &b)
			req.Header.Set("Content-Type", w.FormDataContentType())
			rec := httptest.NewRecorder()

			srv.Mux().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
			}
			var res UploadResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("Failed to parse JSON: %v", err)
			}
			defer os.Remove(res.Path)
			if !strings.HasSuffix(res.Filename, tc.wantExt) {
				t.Errorf("Expected extension %q, got filename %q", tc.wantExt, res.Filename)
			}
		})
	}
}

func TestHandleUploadDisallowedExtension(t *testing.T) {
	srv := createTestServer(t)

	shData := []byte("#!/bin/bash\necho hello\n")
	req := httptest.NewRequest("POST", "/v1/uploads?filename=script.sh", bytes.NewReader(shData))
	req.Header.Set("Content-Type", "application/x-sh")
	rec := httptest.NewRecorder()

	srv.Mux().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 Bad Request for .sh upload, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"html", "htm", "json", "pdf", "xml"} {
		if !strings.Contains(body, want) {
			t.Errorf("Expected 400 error body %q to mention %q", body, want)
		}
	}
}

func TestPruneOldUploads(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ackbar-test-prune-*")
	if err != nil {
		t.Fatalf("MkdirTemp error: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	oldFile := filepath.Join(tmpDir, "old_file.png")
	newFile := filepath.Join(tmpDir, "new_file.png")

	if err := os.WriteFile(oldFile, []byte("old"), 0644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}
	if err := os.WriteFile(newFile, []byte("new"), 0644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	// Set old file modified time to 10 days ago
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, tenDaysAgo, tenDaysAgo)

	PruneOldUploads(tmpDir, 7*24*time.Hour)

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Errorf("Expected old file to be pruned, but it still exists")
	}
	if _, err := os.Stat(newFile); os.IsNotExist(err) {
		t.Errorf("Expected new file to remain, but it was deleted")
	}
}

func TestHandleUploadHEICAndHEIFFiles(t *testing.T) {
	srv := createTestServer(t)

	for _, tc := range []struct {
		name     string
		filename string
		partMIME string
		wantExt  string
	}{
		{name: "heic by filename", filename: "IMG_0001.HEIC", partMIME: "image/heic", wantExt: ".heic"},
		{name: "heif by filename", filename: "photo.heif", partMIME: "image/heif", wantExt: ".heif"},
		{name: "heic by mime", filename: "blob", partMIME: "image/heic", wantExt: ".heic"},
		{name: "heif by mime", filename: "blob", partMIME: "image/heif", wantExt: ".heif"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			w := multipart.NewWriter(&b)
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, tc.filename))
			h.Set("Content-Type", tc.partMIME)
			fw, err := w.CreatePart(h)
			if err != nil {
				t.Fatalf("CreatePart error: %v", err)
			}
			_, _ = fw.Write([]byte("ftypheic"))
			w.Close()

			req := httptest.NewRequest("POST", "/v1/uploads?host=local", &b)
			req.Header.Set("Content-Type", w.FormDataContentType())
			rec := httptest.NewRecorder()

			srv.Mux().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("Expected 200 OK for %s, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
			var res UploadResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("Failed to parse JSON: %v", err)
			}
			defer os.Remove(res.Path)
			if !strings.HasSuffix(res.Filename, tc.wantExt) {
				t.Errorf("Expected extension %q, got filename %q", tc.wantExt, res.Filename)
			}
			if !strings.HasSuffix(res.Path, tc.wantExt) {
				t.Errorf("Expected extension %q, got path %q", tc.wantExt, res.Path)
			}
		})
	}
}

func TestHandleUploadSniffsExtensionlessWebPAndPreservesBytes(t *testing.T) {
	srv := createTestServer(t)

	// Minimal valid RIFF/WEBP payload (magic bytes + VP8X chunk)
	webpBytes := []byte{
		'R', 'I', 'F', 'F', 0x1a, 0x00, 0x00, 0x00,
		'W', 'E', 'B', 'P', 'V', 'P', '8', ' ',
		0x0e, 0x00, 0x00, 0x00, 0x30, 0x01, 0x00, 0x9d,
		0x01, 0x2a, 0x01, 0x00, 0x01, 0x00, 0x02, 0x00,
		0x34, 0x25,
	}

	t.Run("raw empty content-type", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/v1/uploads?host=local", bytes.NewReader(webpBytes))
		rec := httptest.NewRecorder()
		srv.Mux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}
		var res UploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("Failed to parse JSON: %v", err)
		}
		defer os.Remove(res.Path)
		if !strings.HasSuffix(res.Filename, ".webp") {
			t.Errorf("Expected .webp extension, got filename %q", res.Filename)
		}
		got, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatalf("ReadFile error: %v", err)
		}
		if !bytes.Equal(got, webpBytes) {
			t.Errorf("Saved bytes mismatch: got %d bytes, want %d bytes", len(got), len(webpBytes))
		}
	})

	t.Run("raw application/octet-stream", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/v1/uploads?host=local&filename=blob", bytes.NewReader(webpBytes))
		req.Header.Set("Content-Type", "application/octet-stream")
		rec := httptest.NewRecorder()
		srv.Mux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}
		var res UploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("Failed to parse JSON: %v", err)
		}
		defer os.Remove(res.Path)
		if !strings.HasSuffix(res.Filename, ".webp") {
			t.Errorf("Expected .webp extension, got filename %q", res.Filename)
		}
		got, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatalf("ReadFile error: %v", err)
		}
		if !bytes.Equal(got, webpBytes) {
			t.Errorf("Saved bytes mismatch: got %d bytes, want %d bytes", len(got), len(webpBytes))
		}
	})

	t.Run("multipart octet-stream extensionless part", func(t *testing.T) {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", `form-data; name="file"; filename="blob"`)
		h.Set("Content-Type", "application/octet-stream")
		fw, err := w.CreatePart(h)
		if err != nil {
			t.Fatalf("CreatePart error: %v", err)
		}
		_, _ = fw.Write(webpBytes)
		w.Close()

		req := httptest.NewRequest("POST", "/v1/uploads?host=local", &b)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		srv.Mux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}
		var res UploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("Failed to parse JSON: %v", err)
		}
		defer os.Remove(res.Path)
		if !strings.HasSuffix(res.Filename, ".webp") {
			t.Errorf("Expected .webp extension, got filename %q", res.Filename)
		}
		got, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatalf("ReadFile error: %v", err)
		}
		if !bytes.Equal(got, webpBytes) {
			t.Errorf("Saved bytes mismatch: got %d bytes, want %d bytes", len(got), len(webpBytes))
		}
	})

	t.Run("avif by mime", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/v1/uploads?host=local", bytes.NewReader([]byte("ftypavif")))
		req.Header.Set("Content-Type", "image/avif")
		rec := httptest.NewRecorder()
		srv.Mux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}
		var res UploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("Failed to parse JSON: %v", err)
		}
		defer os.Remove(res.Path)
		if !strings.HasSuffix(res.Filename, ".avif") {
			t.Errorf("Expected .avif extension, got filename %q", res.Filename)
		}
	})

	t.Run("octet-stream html payload is not promoted to .html", func(t *testing.T) {
		htmlPayload := []byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>")
		req := httptest.NewRequest("POST", "/v1/uploads?host=local&filename=blob", bytes.NewReader(htmlPayload))
		req.Header.Set("Content-Type", "application/octet-stream")
		rec := httptest.NewRecorder()
		srv.Mux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}
		var res UploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("Failed to parse JSON: %v", err)
		}
		defer os.Remove(res.Path)
		if strings.HasSuffix(res.Filename, ".html") || strings.HasSuffix(res.Filename, ".htm") {
			t.Errorf("Extensionless octet-stream HTML must not be promoted to HTML, got %q", res.Filename)
		}
	})
}
