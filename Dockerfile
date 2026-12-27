FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /dimugo ./cmd/dimugo

FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --create-home dimugo \
 && install -d -o dimugo /data
COPY --from=mwader/static-ffmpeg:9.1@sha256:dd09509d8c2152bfa601c8c20e3dd166bde906d37951b9f7e8bbd922267f5ac9 /ffmpeg /usr/local/bin/ffmpeg
COPY --from=build /dimugo /usr/local/bin/dimugo
# These are the starting versions. The bot keeps a newer yt-dlp in /data.
RUN DIMUGO_DATA_DIR=/opt/tools dimugo tools install
ENV PATH=/opt/tools/bin:$PATH DIMUGO_DATA_DIR=/data
USER dimugo
WORKDIR /data
VOLUME /data
ENTRYPOINT ["dimugo"]
