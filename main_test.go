package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestScans(t *testing.T) {
	root := t.TempDir()
	scans := filepath.Join(root, "scans")
	names := []string{"BRN1 3.pdf", "BRN4 2.pdf"}
	if err := os.CopyFS(scans, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	var lookups, creations, uploads atomic.Int32
	const merged = "collated_BRN1 3.pdf_BRN4 2.pdf.pdf"
	queued := filepath.Join(root, "to_upload", merged)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token test" {
			t.Error("wrong token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/tags/":
			if r.URL.Query().Get("name__iexact") == "Invoices" {
				if creations.Load() < 2 {
					fmt.Fprint(w, `{"results":[]}`)
					return
				}
				fmt.Fprint(w, `{"results":[{"name":"Invoices","id":57}]}`)
				return
			}
			if r.URL.Query().Get("name__iexact") != "R&D + AI" {
				t.Error("missing tag filter")
			}
			if lookups.Add(1) == 1 {
				fmt.Fprint(w, `{"results":[{"name":"R&D + AI","id":42},{"name":"R&D + AI","id":43}]}`)
				return
			}
			fmt.Fprint(w, `{"results":[{"name":"R&D + AI","id":42}]}`)
		case "POST /api/tags/":
			var payload struct{ Name string }
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Name != "Invoices" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("incorrect tag creation request")
			}
			if creations.Add(1) == 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"name":"Invoices","id":57}`)
		case "POST /api/documents/post_document/":
			f, h, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				http.Error(w, "bad form", 400)
				return
			}
			defer f.Close()
			if h.Filename != merged || !slices.Equal(r.MultipartForm.Value["tags"], []string{"42", "57"}) {
				t.Error("wrong upload fields")
			}
			dims, err := api.PageDims(r.Context(), f, model.NewStatelessConfiguration())
			if err != nil || len(dims) != 4 {
				t.Errorf("pages: %v %v", dims, err)
				return
			}
			// Each fixture page is 400 points plus its printed number wide.
			for i, d := range dims {
				if d.Width != float64(401+i) {
					t.Errorf("wrong order: %v", dims)
				}
			}
			if uploads.Add(1) == 1 {
				http.Error(w, "retry", 503)
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("FTP2PPL_ONCE", "true")
	t.Setenv("FTP2PPL_ROOT_DIR", root)
	t.Setenv("FTP2PPL_PAPERLESS_URL", server.URL+"/")
	t.Setenv("FTP2PPL_PAPERLESS_TOKEN", "test")
	t.Setenv("FTP2PPL_PAPERLESS_TAG", " R&D + AI, Invoices, R&D + AI, ")
	t.Setenv("FTP2PPL_HTTP_TIMEOUT", "10s")
	cfg, err := parseArgs(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.timeout != 10*time.Second {
		t.Fatal("incorrect environment settings")
	}
	process := func() error { return run(cfg) }
	if process() == nil {
		t.Fatal("accepted duplicate tags")
	}
	checkPerm(t, queued, 0666)
	pending, err := os.ReadFile(queued)
	if err != nil {
		t.Fatal(err)
	}
	if process() == nil || creations.Load() != 1 {
		t.Fatal("expected tag creation to fail")
	}
	if _, err := os.Stat(queued); err != nil {
		t.Fatal(err)
	}
	if uploads.Load() != 0 {
		t.Fatal("uploaded without tag")
	}
	if process() == nil {
		t.Fatal("missed upload failure")
	}
	if _, err := os.Stat(queued); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "completed"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected completed files: %v %v", entries, err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(scans, name)); !os.IsNotExist(err) {
			t.Fatal("scan not removed")
		}
		want, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		checkPerm(t, filepath.Join(root, "originals", name), 0666)
		got, err := os.ReadFile(filepath.Join(root, "originals", name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("archive %s: %v", name, err)
		}
	}

	if err := process(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(queued); !os.IsNotExist(err) {
		t.Fatal("upload still queued")
	}
	if creations.Load() != 2 {
		t.Fatal("existing tag was recreated on retry")
	}
	checkPerm(t, filepath.Join(root, "completed", merged), 0666)
	archived, err := os.ReadFile(filepath.Join(root, "completed", merged))
	if err != nil || !bytes.Equal(archived, pending) || uploads.Load() != 2 {
		t.Fatal("completed PDF differs from queued PDF")
	}
}

func TestQueuedNameCollision(t *testing.T) {
	scans, originals, queue := t.TempDir(), t.TempDir(), t.TempDir()
	const name = "BRN scan.pdf"
	source := filepath.Join(scans, name)
	queued := filepath.Join(queue, name)
	if err := os.WriteFile(source, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(queued, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stage([]string{source}, 1, originals, queue); !os.IsExist(err) {
		t.Fatalf("expected collision, got %v", err)
	}
	for path, want := range map[string]string{source: "new", queued: "old"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s changed: %q, %v", path, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(originals, name)); !os.IsNotExist(err) {
		t.Fatal("archive left behind")
	}
}

func TestCLI(t *testing.T) {
	t.Setenv("FTP2PPL_PAPERLESS_TOKEN", "private-value")
	t.Setenv("FTP2PPL_HTTP_TIMEOUT", "bad")
	var help bytes.Buffer
	if _, err := parseArgs([]string{"--help"}, &help); err != flag.ErrHelp || bytes.Contains(help.Bytes(), []byte("private-value")) {
		t.Fatal("unsafe or unavailable help")
	}
	if _, err := parseArgs(nil, io.Discard); err == nil {
		t.Fatal("accepted invalid FTP2PPL_HTTP_TIMEOUT")
	}
	t.Setenv("FTP2PPL_ROOT_DIR", "env")
	args := []string{"--once", "--root-dir", "out", "--http-timeout=1m", "--paperless-url", "https://example.org/docs/api/", "--paperless-tag", "test", "--paperless-token", "override"}
	c, err := parseArgs(args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.root != "out" || c.timeout != time.Minute || c.url != "https://example.org/docs/api" || !slices.Equal(c.tagNames, []string{"test"}) || c.token != "override" {
		t.Fatal("flags did not override environment")
	}
	for _, bad := range []string{"--paperless-tag= , ", "--root-dir=", "--paperless-url=file:///tmp", "--http-timeout=0", "--paperless-token=", "extra"} {
		if _, err := parseArgs(append(args, bad), io.Discard); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSingleScanWithOlderArchive(t *testing.T) {
	root := t.TempDir()
	const name = "Invoice 2026.PDF"
	queue := filepath.Join(root, "to_upload", name)
	archive := filepath.Join(root, "completed", name)
	scans := filepath.Join(root, "scans")
	for _, dir := range []string{scans, filepath.Dir(archive)} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join("testdata", "BRN1 3.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scans, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, err := os.ReadFile(queue); err != nil || !bytes.Equal(got, data) {
			t.Error("PDF missing from queue during request")
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"results":[{"name":"from_scanner","id":42}]}`)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil || !slices.Equal(r.MultipartForm.Value["tags"], []string{"42"}) {
			t.Error("expected from_scanner exactly once")
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	t.Setenv("FTP2PPL_PAPERLESS_TAG", "")
	if err := os.Unsetenv("FTP2PPL_PAPERLESS_TAG"); err != nil {
		t.Fatal(err)
	}
	c, err := parseArgs([]string{"--once", "--root-dir", root, "--paperless-url", server.URL, "--paperless-token", "test"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.tagNames, []string{"from_scanner"}) {
		t.Fatalf("default tags: %v", c.tagNames)
	}
	if err := run(c); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(archive); err != nil || string(got) != "previous" {
		t.Fatal("old archive overwritten")
	}
	if got, err := os.ReadFile(filepath.Join(root, "completed", "Invoice 2026-1.PDF")); err != nil || !bytes.Equal(got, data) {
		t.Fatal("missing archived upload")
	}
	if _, err := os.Stat(queue); !os.IsNotExist(err) {
		t.Fatal("upload still queued")
	}
}

func TestExistingDirectoryPermissions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := ensureDir(dir); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "scans")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureDir(link); err == nil {
		t.Fatal("accepted symlink as storage directory")
	}
	checkPerm(t, dir, 0700)
}
