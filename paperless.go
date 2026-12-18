package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type paperless struct {
	url, token string
	tagNames   []string
	timeout    time.Duration
}

func (p paperless) request(method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, p.url+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Token "+p.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := http.Client{Timeout: p.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", path, resp.Status)
	}
	return resp, nil
}

func (p paperless) tagID(name string) (string, error) {
	resp, err := p.request("GET", "/tags/?name__iexact="+url.QueryEscape(name), "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	type tag struct {
		ID   int
		Name string
	}
	var tags struct{ Results []tag }
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return "", err
	}
	if tags.Results != nil && len(tags.Results) == 0 {
		body, err := json.Marshal(map[string]string{"name": name})
		if err != nil {
			return "", err
		}
		created, err := p.request("POST", "/tags/", "application/json", bytes.NewReader(body))
		if err != nil {
			return "", fmt.Errorf("create tag %q: %w", name, err)
		}
		defer created.Body.Close()
		var result tag
		if err := json.NewDecoder(created.Body).Decode(&result); err != nil {
			return "", err
		}
		tags.Results = append(tags.Results, result)
	}
	var ids []int
	for _, tag := range tags.Results {
		if tag.Name == name {
			ids = append(ids, tag.ID)
		}
	}
	if len(ids) != 1 || ids[0] <= 0 {
		return "", fmt.Errorf("expected one valid %s tag", name)
	}
	return strconv.Itoa(ids[0]), nil
}

func (p paperless) upload(path string, tags []string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, tag := range tags {
		if err := form.WriteField("tags", tag); err != nil {
			return err
		}
	}
	part, err := form.CreateFormFile("document", filepath.Base(path))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	resp, err := p.request("POST", "/documents/post_document/", form.FormDataContentType(), &body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func (c config) uploadPDFs(queue string) error {
	files, err := os.ReadDir(queue)
	if err != nil {
		return err
	}
	completed := filepath.Join(c.root, "completed")
	var tags []string
	for _, file := range files {
		if !file.Type().IsRegular() || strings.HasPrefix(file.Name(), ".") || !strings.EqualFold(filepath.Ext(file.Name()), ".pdf") {
			continue
		}
		if len(tags) == 0 {
			for _, name := range c.tagNames {
				id, err := c.tagID(name)
				if err != nil {
					return err
				}
				if !slices.Contains(tags, id) {
					tags = append(tags, id)
				}
			}
			if err := ensureDir(completed); err != nil {
				return err
			}
		}
		path := filepath.Join(queue, file.Name())
		if err := c.uploadQueued(path, completed, tags); err != nil {
			return err
		}
	}
	return nil
}

func (c config) uploadQueued(path, completed string, tags []string) error {
	src, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !src.Mode().IsRegular() {
		return fmt.Errorf("invalid queued file %s", path)
	}
	dest := filepath.Join(completed, src.Name())
	ext := filepath.Ext(dest)
	base := strings.TrimSuffix(dest, ext)
	for n := 1; ; n++ {
		existing, err := os.Lstat(dest)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return err
		}
		// Resume cleanup if interrupted after linking a successful upload.
		if os.SameFile(src, existing) {
			return os.Remove(path)
		}
		dest = fmt.Sprintf("%s-%d%s", base, n, ext)
	}
	log.Printf("Uploading %s", path)
	if err := c.upload(path, tags); err != nil {
		return err
	}
	if err := os.Link(path, dest); err != nil {
		return err
	}
	return os.Remove(path)
}
