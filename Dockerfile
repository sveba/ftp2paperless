# CI replaces this stage with its prebuilt binaries: --build-context binary=dist
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS binary
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /ftp2paperless-linux-$TARGETARCH .

FROM --platform=$BUILDPLATFORM alpine:3 AS rootfs
RUN mkdir /data

FROM scratch
ARG TARGETARCH
COPY --from=rootfs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=rootfs --chown=65532:65532 --chmod=0777 /data/ /data/
COPY --from=binary --chmod=0755 /ftp2paperless-linux-$TARGETARCH /ftp2paperless
USER 65532:65532
EXPOSE 2121/tcp 50000-50010/tcp
ENTRYPOINT ["/ftp2paperless"]
