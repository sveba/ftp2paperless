FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /ftp2paperless . \
    && mkdir /data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build --chown=65532:65532 --chmod=0777 /data/ /data/
COPY --from=build /ftp2paperless /ftp2paperless
USER 65532:65532
EXPOSE 2121/tcp 50000-50010/tcp
ENTRYPOINT ["/ftp2paperless"]
