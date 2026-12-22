# ftp2paperless

ftp2paperless receives scanner PDFs over FTP, combines duplex scans and uploads the results to Paperless.

## Quick start

Build with Go 1.26 or later. Set `FTP2PPL_FTP_PASSWORD` and `FTP2PPL_PAPERLESS_TOKEN` in the process environment.
Replace the example URL with your Paperless address. By default, uploads use only `from_scanner`. The app creates it automatically if missing.

```sh
go build -o ftp2paperless .
export FTP2PPL_FTP_USER=scanner
export FTP2PPL_PAPERLESS_URL=https://paperless.example.org
./ftp2paperless
```

Set the scanner to **passive FTP**, port **2121**, remote directory **/**.
Use unique filenames and upload directly to the final name. FTP lists finished uploads in `scans/` until processing moves them out of the inbox.
Downloads, deletion and access to the other folders are disabled.
Plain FTP sends credentials and documents unencrypted. Use a trusted network.
The default listener binds to all interfaces. Set `FTP2PPL_FTP_ADDR` to a specific local IP and port to restrict it.

Each successful transfer restarts the five-minute wait. Active transfers pause processing.
The server keeps accepting uploads during processing and retries failed batches after another quiet period.
At startup the server checks existing scans and retries queued PDFs without waiting for another upload.
If the newest PDF is still within the quiet period, the batch waits only for the remaining time.
Use `./ftp2paperless --once` to process existing scans and retry queued uploads without starting FTP.

### Passive FTP ports

Allow inbound TCP from the scanner to the control port (default `2121`) and the passive data ports (default `50000-50010`, inclusive). Listings and uploads both use data connections. If you set `FTP2PPL_FTP_ADDR=:21`, allow TCP port 21 instead of 2121 and keep the data range open.

To change the data ports, use `--ftp-passive-ports 51000-51020` or set `FTP2PPL_FTP_PASSIVE_PORTS=51000-51020`. Match the firewall rules to the chosen range. Both endpoints must be between 1 and 65535, with the lower port first.

## Docker

Build the image from the repository root. The following example uses Linux host networking so the scanner can reach the passive FTP data ports as well as the control port. Set the four environment variables in your shell first. Use a Paperless URL reachable from the host.

```sh
docker build -t ftp2paperless .
docker run --rm --network host \
  --mount type=volume,source=ftp2paperless-data,target=/data \
  -e FTP2PPL_FTP_PASSIVE_PORTS=50000-50010 \
  -e FTP2PPL_FTP_USER -e FTP2PPL_FTP_PASSWORD \
  -e FTP2PPL_PAPERLESS_URL -e FTP2PPL_PAPERLESS_TOKEN \
  ftp2paperless
```

The container runs as UID and GID `65532`. If you bind-mount an existing directory at `/data`, grant that user write access. With `--network host`, Docker uses the host ports directly. For bridge networking, publish both the control port and the matching data range, for example `-p 2121:2121 -p 50000-50010:50000-50010`. The scanner must be able to reach the address advertised by the FTP server.

### Run in the background on port 21

This example uses the locally built image above. Export `FTP2PPL_FTP_PASSWORD`, `FTP2PPL_PAPERLESS_TOKEN` and `FTP2PPL_PAPERLESS_URL` in your shell first. Use a Paperless URL reachable from the container. Make sure UID/GID `1000:1000` can write to `./scans`.

```sh
mkdir -p ./scans
docker run -d \
  --name ftp2paperless \
  --restart unless-stopped \
  --user 1000:1000 \
  --mount "type=bind,source=$PWD/scans,target=/data" \
  -p 21:2121/tcp \
  -p 50000-50010:50000-50010/tcp \
  -e FTP2PPL_FTP_ADDR=:2121 \
  -e FTP2PPL_FTP_PASSIVE_PORTS=50000-50010 \
  -e FTP2PPL_FTP_USER=brother \
  -e FTP2PPL_FTP_PASSWORD \
  -e FTP2PPL_PAPERLESS_URL \
  -e FTP2PPL_PAPERLESS_TOKEN \
  ftp2paperless
```

Connect the scanner to the Docker host on port **21**. Docker forwards connections to port **2121** inside the container so the application can run as a non-root user. The bind mount stores incoming files in `./scans/scans/` and completed PDFs in `./scans/completed/`.

If the scanner tries to connect to an unreachable container IP for passive transfers, use the Linux host networking example above.

## Builds and releases

The **Build** workflow tests the Go code, runs `go vet`, builds Linux AMD64 and ARM64 binaries and smoke-tests the container. Pushes to `main`, pull requests and manual runs provide a downloadable `ftp2paperless-linux` workflow artifact.

Pushing a Git tag such as `v1.2.3` also publishes a release after the checks pass. Tags containing a hyphen, such as `v1.2.3-beta`, are marked as pre-releases. If you create the release in the GitHub UI, the workflow adds the binaries to it and keeps your release settings.

- **GitHub Releases** contains `ftp2paperless-linux-amd64` and `ftp2paperless-linux-arm64`. Run `chmod +x` on the downloaded binary.
- **GitHub Container Registry** hosts one multi-architecture image. Docker selects the matching Linux AMD64 or ARM64 image automatically. For example, replace `owner/repository` with the lowercase GitHub repository path in `docker pull ghcr.io/owner/repository:v1.2.3`. Use the version tag for deployment. The workflow leaves `latest` unchanged. The image contains the same binaries as the release.

Only the tag publishing job requests write access to contents and packages. It uses the repository's built-in `GITHUB_TOKEN`.

## Configuration

**Upgrading** — Rename every application environment variable before restarting.
For example, `PAPERLESS_TOKEN` becomes `FTP2PPL_PAPERLESS_TOKEN`. The Go program ignores unprefixed names.
Check the Paperless URL and root directory before starting, since pending scans are processed automatically.

Command-line flags override environment variables, which override defaults.
Run `./ftp2paperless --help` or `./ftp2paperless -h` to print the options.
Use environment variables for secrets to keep them out of command-line arguments.

| Flag | Environment variable | Default | Purpose |
| --- | --- | --- | --- |
| `--root-dir` | `FTP2PPL_ROOT_DIR` | `./data` | Parent of all local storage folders |
| `--ftp-addr` | `FTP2PPL_FTP_ADDR` | `:2121` | FTP listen address and port |
| `--ftp-passive-ports` | `FTP2PPL_FTP_PASSIVE_PORTS` | `50000-50010` | Inclusive TCP port range for listings and uploads |
| `--ftp-user` | `FTP2PPL_FTP_USER` | Required for FTP | Single FTP username |
| `--ftp-password` | `FTP2PPL_FTP_PASSWORD` | Required for FTP | FTP password |
| `--upload-delay` | `FTP2PPL_UPLOAD_DELAY` | `5m` | Quiet period after the last successful FTP transfer |
| `--once` | `FTP2PPL_ONCE` | `false` | Process eligible scans and queued PDFs, then exit without starting FTP |
| `--paperless-url` | `FTP2PPL_PAPERLESS_URL` | `http://paperless:8080` | Paperless server URL with or without `/api` |
| `--paperless-token` | `FTP2PPL_PAPERLESS_TOKEN` | Required | Paperless API token |
| `--paperless-tag` | `FTP2PPL_PAPERLESS_TAG` | `from_scanner` | Comma-separated list of exact Paperless tag names |
| `--http-timeout` | `FTP2PPL_HTTP_TIMEOUT` | `5m` | Timeout for each Paperless request |

Durations accept Go units such as `30s`, `5m` and `1h30m`. The upload delay and HTTP timeout must be positive.
The upload delay applies only to FTP mode. One-shot mode processes existing PDFs immediately.

### Paperless tags

By default, ftp2paperless applies only `from_scanner`. Before uploading a PDF, it looks up each configured tag by exact name. It reuses existing tags and automatically creates missing ones.

The Paperless account associated with `FTP2PPL_PAPERLESS_TOKEN` needs permission to **view tags** and **add tags** if any are missing.

To apply two tags, set the environment variable before starting the server.

```sh
export FTP2PPL_PAPERLESS_TAG="from_scanner,to_paperless_ai"
```

A custom list replaces the default. For example, `--paperless-tag "Invoices, Tax"` applies only `Invoices` and `Tax`.
Whitespace around names, duplicates and empty entries are ignored. Supply at least one name.

If a lookup fails, returns ambiguous matches, or tag creation fails, the PDF stays in `to_upload/`. The FTP server retries after the next quiet period. In one-shot mode, run `./ftp2paperless --once` again after fixing the issue.

## PDF processing

ftp2paperless can reconstruct a double-sided document scanned in two passes. It reads all PDFs in `scans/` and its subfolders, regardless of filename or extension case. It queues each single-page PDF unchanged, then groups multipage PDFs by page count across the entire batch.

| Multipage PDFs with the same page count | What happens |
| --- | --- |
| One | The PDF is queued unchanged. |
| Two | The app combines the two scans into one PDF as shown below. |
| Three or more | The app leaves the group in `scans/` for manual sorting and continues with other groups. |

### Scanning both sides in two passes

Scan the fronts in reading order, then scan the backs in reverse order. Save both PDFs in the same folder and name them so the front scan sorts first, for example `01-front.pdf` and `02-back.pdf`. Finish both uploads before the quiet period expires.

For a four-page document, the app reverses the page order of the second PDF and alternates pages from the two scans, starting with the front. Page orientation stays unchanged.

| Step | Page order |
| --- | --- |
| Front scan | 1, 3 |
| Back scan | 4, 2 |
| Back scan after reversal | 2, 4 |
| Combined PDF | **1, 2, 3, 4** |

The app saves both original scans in `originals/` and queues only the combined PDF in `to_upload/`. After Paperless accepts it, the combined PDF moves to `completed/`.

**Keep unrelated scans with the same page count in separate batches.** The app pairs files by page count and uses alphabetical order of the full paths to decide which scan comes first. Files in different subfolders can still be paired.

## Storage

The default root is `./data` relative to the working directory. To change it, run
`./ftp2paperless --root-dir /srv/ftp2paperless` or set `FTP2PPL_ROOT_DIR`.
On Unix, new storage folders use `0777` and finished uploads and generated PDFs use `0666`, regardless of umask.
All local users who can reach the folders can read, modify or delete scans. Use trusted storage.
Existing directories retain their permissions. Temporary uploads stay private until the transfer finishes.

- `scans/` receives FTP uploads and is scanned recursively.
- `to_upload/` holds the final PDFs on disk before Paperless is contacted. Failed uploads stay here for retry.
- `completed/` holds the exact PDFs accepted by the Paperless upload endpoint. A numeric suffix preserves existing files with the same name.
- `originals/` preserves both input scans when two PDFs are merged.

Existing files from older versions stay where they are. Older `completed/` entries may be raw scans.

When upgrading, replace the two old directory settings with the new root.
To reuse an existing archive and queue, set the root to the former Paperless directory.
Move any unprocessed scans into its `scans/` folder. Files are not migrated automatically.

## License

ftp2paperless is licensed under the [Zero-Clause BSD license (0BSD)](LICENSE).
You may use, modify and redistribute the project code for any purpose, including commercial use, without attribution. Third-party dependencies retain their own licenses.
