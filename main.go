package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

func main() {
	c, err := parseArgs(os.Args[1:], os.Stderr)
	if err == flag.ErrHelp {
		return
	}
	if err != nil {
		log.Print(err)
		os.Exit(2)
	}
	if c.once {
		err = run(c)
	} else {
		err = serveFTP(c)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func run(c config) error {
	queue := filepath.Join(c.root, "to_upload")
	if err := c.processPDFs(queue); err != nil {
		return err
	}
	return c.uploadPDFs(queue)
}

func (c config) scanDir() string {
	return filepath.Join(c.root, "scans")
}

func ensureDir(dir string) error {
	err := os.Mkdir(dir, 0700)
	if os.IsNotExist(err) {
		if err := ensureDir(filepath.Dir(dir)); err != nil {
			return err
		}
		err = os.Mkdir(dir, 0700)
	}
	if err != nil && !os.IsExist(err) {
		return err
	}
	created := err == nil
	// Keep the sibling directories distinct even with pre-existing symlinks.
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory, not a symlink", dir)
	}
	if !created {
		return nil
	}
	// Use the verified directory handle so a replaced path cannot redirect chmod.
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("directory changed during creation: %s", dir)
	}
	return f.Chmod(0777)
}

// Share finished files regardless of umask, keeping partial writes private.
func publishFile(f *os.File, dest string) error {
	if err := f.Chmod(0666); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Link(f.Name(), dest)
}
