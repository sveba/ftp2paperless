package main

import (
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	ftp "github.com/fclairamb/ftpserverlib"
)

type config struct {
	passivePorts                  ftp.PortRange
	ftpAddr, ftpUser, ftpPassword string
	delay                         time.Duration
	once                          bool
	root                          string
	paperless
}

func envName(name string) string {
	return "FTP2PPL_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

func parseArgs(args []string, out io.Writer) (config, error) {
	var c config
	flags := flag.NewFlagSet("ftp2paperless", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: ftp2paperless [flags]\nReceive FTP uploads and process scans after a quiet period. Flags override environment variables.")
		flags.PrintDefaults()
	}
	flags.StringVar(&c.ftpAddr, "ftp-addr", ":2121", "FTP listen address")
	ports := flags.String("ftp-passive-ports", "50000-50010", "Inclusive passive FTP data port range (start-end)")
	flags.StringVar(&c.ftpUser, "ftp-user", "", "FTP username")
	flags.StringVar(&c.ftpPassword, "ftp-password", "", "FTP password, prefer the environment to keep it out of process listings")
	flags.DurationVar(&c.delay, "upload-delay", 5*time.Minute, "Quiet period after the last FTP upload")
	flags.BoolVar(&c.once, "once", false, "Process existing scans once without FTP")
	flags.StringVar(&c.root, "root-dir", "./data", "Root folder for scans, to_upload, completed and originals")
	flags.StringVar(&c.url, "paperless-url", "http://paperless:8080", "Paperless URL with or without /api")
	flags.StringVar(&c.token, "paperless-token", "", "Required API token, prefer the environment to keep it out of process listings")
	tagList := flags.String("paperless-tag", "from_scanner", "Comma-separated list of exact Paperless tag names")
	flags.DurationVar(&c.timeout, "http-timeout", 5*time.Minute, "Timeout per Paperless request")
	flags.VisitAll(func(f *flag.Flag) { f.Usage += " (" + envName(f.Name) + ")" })
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	if flags.NArg() != 0 {
		return c, fmt.Errorf("unexpected positional argument, use --help for usage")
	}
	explicit := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	var envErr error
	flags.VisitAll(func(f *flag.Flag) {
		key := envName(f.Name)
		if value, ok := os.LookupEnv(key); ok && !explicit[f.Name] && envErr == nil {
			if err := f.Value.Set(value); err != nil {
				envErr = fmt.Errorf("%s: %w", key, err)
			}
		}
	})
	if envErr != nil {
		return c, envErr
	}
	if strings.TrimSpace(c.token) == "" {
		return c, fmt.Errorf("set FTP2PPL_PAPERLESS_TOKEN or --paperless-token")
	}
	if !c.once && (strings.TrimSpace(c.ftpUser) == "" || strings.TrimSpace(c.ftpPassword) == "" || strings.TrimSpace(c.ftpAddr) == "") {
		return c, fmt.Errorf("FTP requires FTP2PPL_FTP_ADDR, FTP2PPL_FTP_USER and FTP2PPL_FTP_PASSWORD")
	}
	start, end, ok := strings.Cut(*ports, "-")
	low, lowErr := strconv.Atoi(start)
	high, highErr := strconv.Atoi(end)
	if !ok || lowErr != nil || highErr != nil || low < 1 || high > 65535 || low > high {
		return c, fmt.Errorf("ftp-passive-ports must be start-end with 1 <= start <= end <= 65535")
	}
	c.passivePorts = ftp.PortRange{Start: low, End: high}
	if c.delay <= 0 {
		return c, fmt.Errorf("upload-delay must be positive")
	}
	for name := range strings.SplitSeq(*tagList, ",") {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(c.tagNames, name) {
			c.tagNames = append(c.tagNames, name)
		}
	}
	if strings.TrimSpace(c.root) == "" || len(c.tagNames) == 0 {
		return c, fmt.Errorf("root-dir and paperless-tag must be nonempty")
	}
	if c.timeout <= 0 {
		return c, fmt.Errorf("http-timeout must be positive")
	}
	u, err := url.Parse(c.url)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return c, fmt.Errorf("paperless-url must be an HTTP(S) URL without credentials, query or fragment")
	}
	c.url = strings.TrimSuffix(strings.TrimRight(c.url, "/"), "/api") + "/api"
	return c, nil
}
