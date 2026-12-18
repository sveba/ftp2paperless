package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func (c config) walkScans(visit func(string, time.Time)) error {
	return filepath.WalkDir(c.scanDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(d.Name()), ".pdf") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		visit(path, info.ModTime())
		return nil
	})
}

func (c config) processPDFs(queue string) error {
	scanDir := c.scanDir()
	if err := ensureDir(scanDir); err != nil {
		return err
	}
	originalsDir := filepath.Join(c.root, "originals")
	if err := ensureDir(queue); err != nil {
		return err
	}
	var scans []string
	err := c.walkScans(func(path string, _ time.Time) {
		scans = append(scans, path)
	})
	if err != nil {
		return err
	}
	sort.Strings(scans)
	groups := map[int][]string{}
	for _, path := range scans {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		pages, err := api.PageCount(context.Background(), file, model.NewStatelessConfiguration())
		err = errors.Join(err, file.Close())
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		log.Printf("%s: %d pages", path, pages)
		if pages == 1 {
			if err := stage([]string{path}, pages, originalsDir, queue); err != nil {
				return err
			}
		} else {
			groups[pages] = append(groups[pages], path)
		}
	}
	for pages, paths := range groups {
		if len(paths) > 2 {
			log.Printf("Skipping %d scans with %d pages each", len(paths), pages)
			continue
		}
		if err := stage(paths, pages, originalsDir, queue); err != nil {
			return err
		}
	}
	return nil
}

func collate(front, back []byte, pages int) ([]byte, error) {
	ctx := context.Background()
	conf := model.NewStatelessConfiguration()
	var reversed, output bytes.Buffer
	order := make([]string, pages)
	for i := range pages {
		order[i] = strconv.Itoa(pages - i)
	}
	if err := api.Collect(ctx, bytes.NewReader(back), &reversed, order, conf); err != nil {
		return nil, err
	}
	if err := api.MergeCreateZip(ctx, bytes.NewReader(front), bytes.NewReader(reversed.Bytes()), &output, conf); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func writeNew(path string, data []byte) error {
	// Publish complete files only, without replacing an existing scan.
	f, err := os.CreateTemp(filepath.Dir(path), ".scan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return publishFile(f, path)
}

func stage(paths []string, pages int, originalsDir, queue string) error {
	if len(paths) == 1 {
		dest := filepath.Join(queue, filepath.Base(paths[0]))
		if err := os.Link(paths[0], dest); err != nil {
			return err
		}
		return os.Remove(paths[0])
	}
	if err := ensureDir(originalsDir); err != nil {
		return err
	}
	originals := make([][]byte, len(paths))
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		originals[i] = data
	}
	data, err := collate(originals[0], originals[1], pages)
	if err != nil {
		return err
	}
	name := "collated_" + filepath.Base(paths[0]) + "_" + filepath.Base(paths[1]) + ".pdf"
	var destinations []string
	for _, path := range paths {
		destinations = append(destinations, filepath.Join(originalsDir, filepath.Base(path)))
	}
	destinations = append(destinations, filepath.Join(queue, name))
	for i, content := range append(originals, data) {
		if err := writeNew(destinations[i], content); err != nil {
			for _, file := range destinations[:i] {
				os.Remove(file)
			}
			return err
		}
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}
