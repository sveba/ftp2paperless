# ftp2paperless development instructions

## Code organization

Maintain the Go application using the Go version in `go.mod`. Keep changes focused and check callers, tests and documentation together. The legacy Python test is historical reference material.

| File | Responsibility |
| --- | --- |
| `main.go` | Startup, batch coordination, directory creation and safe file publication |
| `cli.go` | Flags, environment variables, defaults and validation |
| `ftp.go` | FTP authentication, inbox access, transfer events and scheduling |
| `pdf.go` | Scan discovery, page counting, duplex assembly and local staging |
| `paperless.go` | Tag lookup and creation, document upload and archiving |

Keep PDF processing in Go with stateless pdfcpu configurations. The standalone binary must run without Docker, PDFtk, curl or jq.

## Configuration

- Use `envName` for every configuration flag. It adds `FTP2PPL_`, uppercases the flag name and converts hyphens to underscores. Explicit flags override environment variables, which override defaults.
- Keep `--help` usable without credentials. Keep secrets out of code, logs, examples, build artifacts and test output.
- Keep the README configuration table synchronized with every flag, environment variable, default and purpose. Document changes that affect existing deployments.
- Use one storage root, `--root-dir` or `FTP2PPL_ROOT_DIR`, defaulting to `./data` relative to the working directory. All PDFs qualify regardless of filename or age. The FTP quiet period controls batch timing.

## FTP and scheduling

- Start the single-user passive FTP server immediately. Require a username and password. Configure the listen address with `--ftp-addr`, defaulting to `:2121`. Use `--ftp-passive-ports` for data connections, defaulting to `50000-50010` inclusive. Plain FTP requires a trusted network.
- Allow uploads and listings of finished files at the top level of `scans/`. Preserve LIST, NLST, MLSD and SIZE. Hide partial transfers, reject overwrites and path traversal, and keep downloads, deletions and sibling folders inaccessible.
- At startup, check existing scans and queued PDFs without waiting for another transfer. Use the newest PDF modification time to calculate the remaining quiet period. Start immediately if the period has elapsed.
- Use `--upload-delay` (default `5m`) as the only delay. Active transfers prevent a new batch from starting. Each successful transfer restarts the full wait. Failed transfers must never publish partial files.
- Serialize batches while continuing to accept uploads. Retry failed batches after another quiet period.
- In `--once` mode, process existing scans and queued uploads immediately, then exit. Skip FTP startup and FTP credential checks.

## PDF processing and storage

- Search `scans/` recursively for regular files with a case-insensitive `.pdf` extension. Queue each single-page scan unchanged.
- Group multipage PDFs by page count across all subfolders. Queue a lone scan unchanged. Leave groups of three or more in `scans/` for manual sorting and continue with other groups.
- For exactly two scans, sort by full path. Keep the first PDF in order, reverse the second PDF's page order and interleave pages starting with the first. Preserve page orientation. Fronts `1, 3` and backs `4, 2` must produce `1, 2, 3, 4`.
- Preserve both source PDFs in `originals/` and queue only the combined PDF. Save final documents in `to_upload/` before contacting Paperless. Protect existing files from overwrites and keep source files until staging succeeds.
- On Unix, create storage directories with mode `0777` and publish finished uploads and generated PDFs with mode `0666`, even under a restrictive umask. Keep temporary files private and preserve existing directory permissions. Reject symlinks in place of storage directories.

## Paperless

- Default to `http://paperless:8080`. Accept URLs with or without the trailing `/api`. Require an API token in both modes and apply the configured timeout to each request.
- Treat `--paperless-tag` as the complete comma-separated list. It defaults to `from_scanner` alone. Trim whitespace, skip empty entries, deduplicate names and require at least one tag.
- Resolve exact names once per batch. Create a missing tag only after a successful lookup returns an empty result list. Reject ambiguous or invalid responses. Send each distinct ID once as a repeated multipart `tags` field alongside `document`.
- Leave PDFs queued if tag resolution, creation or upload fails. Move the exact submitted PDF to `completed/` only after a successful HTTP response. Preserve older archives with numeric suffixes on filename collisions.

## Verification

- Format edited Go files with `gofmt`. For code changes, run `go test -race ./...`, `go vet ./...` and `go build -o ftp2paperless .`. Compare `./ftp2paperless --help` with the README after configuration changes.
- Use temporary storage roots, sample PDFs from `testdata/`, dummy credentials and a local mock Paperless endpoint. Keep live scans and production services untouched.
- Cover behavior changes with focused tests. Use `testing/synctest` for scheduling, a passive FTP client for transfer and listing checks, and a restrictive umask for permissions checks.
- For build changes, lint `.github/workflows/build.yml` with `actionlint` and verify both Linux architectures. When a container engine is available, run the workflow's network-disabled smoke test.

## Docker and releases

- Keep the multi-stage Docker build, static Go binary, CA certificates and non-root runtime (UID/GID `65532`). Preserve writable storage at `/data`. Exclude credentials, local scans and host binaries from the build context.
- Keep ordinary CI jobs read-only. Run tests, vet, Linux AMD64 and ARM64 builds and a container smoke test before publishing.
- Only a pushed Git tag triggers publication. Attach both Linux binaries to GitHub Releases and publish one multi-architecture image to GitHub Container Registry under the version tag. Leave `latest` unchanged. Restrict write permissions to the publishing job.
