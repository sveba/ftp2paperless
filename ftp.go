package main

import (
	"crypto/subtle"
	"crypto/tls"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	ftp "github.com/fclairamb/ftpserverlib"
	"github.com/spf13/afero"
)

type transferEvent int

const (
	started transferEvent = iota
	completed
	failed
)

func (c config) startupDue() time.Time {
	// Keep duplex scans together even if the server restarted mid-batch.
	due := time.Now()
	err := c.walkScans(func(_ string, modified time.Time) {
		if ready := modified.Add(c.delay); ready.After(due) {
			due = ready
		}
	})
	if err != nil {
		log.Printf("Checking existing scans: %v", err)
		return time.Now().Add(c.delay)
	}
	return due
}

func schedule(events <-chan transferEvent, delay time.Duration, due time.Time, process func() error) {
	var active int
	var done chan error
	for {
		var timer <-chan time.Time
		if active == 0 && done == nil && !due.IsZero() {
			timer = time.After(time.Until(due))
		}
		select {
		case event, ok := <-events:
			if !ok {
				return
			}
			if event == started {
				active++
			} else {
				active--
				if event == completed {
					due = time.Now().Add(delay)
				}
			}
		case <-timer:
			due = time.Time{}
			done = make(chan error, 1)
			go func(result chan error) { result <- process() }(done)
		case err := <-done:
			done = nil
			if err != nil {
				log.Printf("Processing failed: %v", err)
				if due.IsZero() {
					due = time.Now().Add(delay)
				}
			}
		}
	}
}

type inbox struct {
	afero.Fs
	cfg    config
	events chan transferEvent
}

func serveFTP(c config) error {
	if err := ensureDir(c.scanDir()); err != nil {
		return err
	}
	d := &inbox{Fs: afero.NewReadOnlyFs(afero.NewMemMapFs()), cfg: c, events: make(chan transferEvent)}
	server := ftp.NewFtpServer(d)
	if err := server.Listen(); err != nil {
		return err
	}
	go func() { schedule(d.events, c.delay, c.startupDue(), func() error { return run(c) }) }()
	log.Printf("FTP listening on %s, processing after %s of inactivity", server.Addr(), c.delay)
	return server.Serve()
}

func (d *inbox) GetSettings() (*ftp.Settings, error) {
	return &ftp.Settings{
		ListenAddr:               d.cfg.ftpAddr,
		PassiveTransferPortRange: d.cfg.passivePorts,
		DisableActiveMode:        true,
		DisableSite:              true,
		DisableMFMT:              true,
		DefaultTransferType:      ftp.TransferTypeBinary,
		DisableASCIIConversion:   true,
	}, nil
}
func (*inbox) ClientConnected(ftp.ClientContext) (string, error) { return "ftp2paperless", nil }
func (*inbox) ClientDisconnected(ftp.ClientContext)              {}
func (*inbox) GetTLSConfig() (*tls.Config, error)                { return nil, nil }
func (d *inbox) AuthUser(_ ftp.ClientContext, user, password string) (ftp.ClientDriver, error) {
	if user != d.cfg.ftpUser || subtle.ConstantTimeCompare([]byte(password), []byte(d.cfg.ftpPassword)) != 1 {
		return nil, os.ErrPermission
	}
	return d, nil
}

// FTP exposes only finished files at the top level of the scan inbox.
func (d *inbox) Stat(name string) (os.FileInfo, error) {
	if name == "/" {
		return os.Stat(d.cfg.scanDir())
	}
	name = strings.TrimPrefix(name, "/")
	if !validName(name) {
		return nil, os.ErrPermission
	}
	info, err := os.Lstat(filepath.Join(d.cfg.scanDir(), name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return info, nil
}

func validName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "\r\n")
}

func (d *inbox) ReadDir(name string) ([]os.FileInfo, error) {
	if name != "/" {
		return nil, os.ErrPermission
	}
	entries, err := os.ReadDir(d.cfg.scanDir())
	if err != nil {
		return nil, err
	}
	var files []os.FileInfo
	for _, entry := range entries {
		if !validName(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, info)
	}
	return files, nil
}

type upload struct {
	*os.File
	dest    string
	events  chan transferEvent
	aborted bool
}

func (d *inbox) GetHandle(name string, flags int, offset int64) (ftp.FileTransfer, error) {
	name = strings.TrimPrefix(name, "/")
	if flags&os.O_WRONLY == 0 || flags&os.O_APPEND != 0 || offset != 0 || !validName(name) {
		return nil, os.ErrPermission
	}
	f, err := os.CreateTemp(d.cfg.scanDir(), ".upload-*")
	if err != nil {
		return nil, err
	}
	d.events <- started
	return &upload{File: f, dest: filepath.Join(d.cfg.scanDir(), name), events: d.events}, nil
}

func (u *upload) TransferError(error) { u.aborted = true }
func (u *upload) Close() error {
	defer os.Remove(u.Name())
	if u.aborted {
		u.events <- failed
		return u.File.Close()
	}
	err := publishFile(u.File, u.dest)
	if err == nil {
		log.Printf("Received %q", filepath.Base(u.dest))
		u.events <- completed
		return nil
	}
	u.events <- failed
	if os.IsExist(err) {
		return os.ErrExist
	}
	return err
}
