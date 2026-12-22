package main

import (
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestQuietPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := make(chan transferEvent)
		defer close(events)
		var runs atomic.Int32
		finish := make(chan struct{})
		go schedule(events, 5*time.Minute, time.Time{}, func() error { runs.Add(1); <-finish; return nil })
		send := func(e transferEvent) { events <- e; synctest.Wait() }
		check := func(wait time.Duration, want int32) {
			t.Helper()
			time.Sleep(wait)
			synctest.Wait()
			if runs := runs.Load(); runs != want {
				t.Fatalf("got %d runs, want %d", runs, want)
			}
		}
		send(started)
		send(failed)
		check(6*time.Minute, 0)
		send(started)
		send(completed)
		check(4*time.Minute, 0)
		send(started)
		check(2*time.Minute, 0)
		send(completed)
		check(5*time.Minute-time.Second, 0)
		check(time.Second, 1)
		send(started)
		send(completed)
		check(6*time.Minute, 1)
		close(finish)
		check(time.Second, 2)
		check(6*time.Minute, 2)
	})
}

func TestInbox(t *testing.T) {
	t.Setenv("FTP2PPL_PAPERLESS_TOKEN", "test")
	t.Setenv("FTP2PPL_FTP_USER", "scanner")
	t.Setenv("FTP2PPL_FTP_ADDR", "127.0.0.1:2021")
	t.Setenv("FTP_ADDR", "ignored")
	t.Setenv("FTP2PPL_FTP_PASSWORD", "")
	t.Setenv("FTP2PPL_ONCE", "false")
	t.Setenv("FTP2PPL_UPLOAD_DELAY", "5m")
	if _, err := parseArgs(nil, io.Discard); err == nil {
		t.Fatal("accepted empty password")
	}
	t.Setenv("FTP2PPL_FTP_PASSWORD", "secret")
	c, err := parseArgs([]string{"--root-dir", filepath.Join(t.TempDir(), "data"), "--upload-delay=1m"}, io.Discard)
	if err != nil || c.delay != time.Minute || c.ftpAddr != "127.0.0.1:2021" {
		t.Fatalf("FTP options: %v", err)
	}
	scans := filepath.Join(c.root, "scans")
	if err := ensureDir(scans); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{c.root, scans} {
		checkPerm(t, dir, 0777)
	}
	d := &inbox{cfg: c, events: make(chan transferEvent, 2)}
	if _, err := d.AuthUser(nil, "scanner", "incorrect"); err == nil {
		t.Fatal("accepted bad password")
	}
	if _, err := d.AuthUser(nil, "scanner", "secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetHandle("/../outside", os.O_WRONLY, 0); err == nil {
		t.Fatal("accepted path traversal")
	}
	for _, abort := range []bool{true, false} {
		f, err := d.GetHandle("/BRN.pdf", os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("scan")); err != nil {
			t.Fatal(err)
		}
		files, err := d.ReadDir("/")
		if err != nil || len(files) != 0 {
			t.Fatal("partial file listed")
		}
		path := filepath.Join(scans, "BRN.pdf")
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("partial file visible")
		}
		want := completed
		if abort {
			f.(*upload).TransferError(io.ErrUnexpectedEOF)
			want = failed
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if <-d.events != started || <-d.events != want {
			t.Fatal("incorrect transfer events")
		}
		if abort {
			entries, err := os.ReadDir(scans)
			if err != nil || len(entries) != 0 {
				t.Fatal("aborted upload left files")
			}
		} else if data, err := os.ReadFile(path); err != nil || string(data) != "scan" {
			t.Fatal("upload missing")
		}
	}
	files, err := d.ReadDir("/")
	if err != nil || len(files) != 1 || files[0].Name() != "BRN.pdf" {
		t.Fatalf("listing: %v %v", files, err)
	}
	checkPerm(t, filepath.Join(scans, "BRN.pdf"), 0666)
	info, err := d.Stat("/BRN.pdf")
	if err != nil || info.Size() != 4 {
		t.Fatal("incorrect file metadata")
	}
}

func TestStartupScans(t *testing.T) {
	for _, age := range []time.Duration{8 * time.Minute, 3 * time.Minute} {
		t.Run(age.String(), func(t *testing.T) {
			c := config{root: t.TempDir(), delay: 5 * time.Minute}
			if err := os.Mkdir(c.scanDir(), 0700); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				for name, modified := range map[string]time.Time{
					"front.pdf":   now.Add(-10 * time.Minute),
					"reverse.PDF": now.Add(-age),
				} {
					path := filepath.Join(c.scanDir(), name)
					if err := os.WriteFile(path, nil, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(path, modified, modified); err != nil {
						t.Fatal(err)
					}
				}
				events := make(chan transferEvent)
				defer close(events)
				runs := make(chan time.Time, 1)
				go schedule(events, c.delay, c.startupDue(), func() error { runs <- time.Now(); return nil })
				want := max(time.Duration(0), c.delay-age)
				select {
				case started := <-runs:
					if got := started.Sub(now); got != want {
						t.Fatalf("started after %s, want %s", got, want)
					}
				case <-time.After(c.delay):
					t.Fatal("no startup run")
				}
			})
		})
	}
}

func checkPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s permissions %04o, want %04o", path, got, want)
	}
}

func TestPassivePorts(t *testing.T) {
	t.Setenv("FTP2PPL_PAPERLESS_TOKEN", "test")
	t.Setenv("FTP2PPL_FTP_PASSIVE_PORTS", "51000-51005")
	c, err := parseArgs([]string{"--once"}, io.Discard)
	if err != nil || c.passivePorts.Start != 51000 || c.passivePorts.End != 51005 {
		t.Fatalf("environment range: %v %v", c.passivePorts, err)
	}
	c, err = parseArgs([]string{"--once", "--ftp-passive-ports=65535-65535"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := (&inbox{cfg: c}).GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	advertised, listening, ok := settings.PassiveTransferPortRange.FetchNext()
	if !ok || advertised != 65535 || listening != 65535 {
		t.Fatalf("unexpected ports %d %d", advertised, listening)
	}
	for _, bad := range []string{"", "50000", "0-1", "2-1", "1-65536", "1-2-3", "a-b"} {
		if _, err := parseArgs([]string{"--once", "--ftp-passive-ports=" + bad}, io.Discard); err == nil {
			t.Errorf("accepted invalid range %q", bad)
		}
	}
}
