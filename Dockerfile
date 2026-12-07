FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/musiclub ./cmd/musiclub
RUN mkdir /out/data

# The yt-dlp binary needs zlib, which distroless lacks. Debian 12, to match it.
FROM debian:bookworm-slim AS zlib

# cc rather than static: yt-dlp needs the C library
FROM gcr.io/distroless/cc-debian12:nonroot
COPY --from=zlib /lib/x86_64-linux-gnu/libz.so.1 /usr/lib/x86_64-linux-gnu/libz.so.1
# yt-dlp downloads songs, using qjs to run YouTube's JavaScript. It is the latest
# release, as YouTube often breaks old ones: rebuild to update it. Both are x86-64.
ADD --chmod=755 https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux /usr/local/bin/yt-dlp
ADD --chmod=755 --checksum=sha256:85ded23b9fabe8c1644fc40a8d2bbdd71157affcbd807359c618cc717ee24d7d \
    https://github.com/quickjs-ng/quickjs/releases/download/v0.18.0/qjs-linux-x86_64 /usr/local/bin/qjs
# fail the build if either can't run here
RUN ["/usr/local/bin/yt-dlp", "--version"]
RUN ["/usr/local/bin/qjs", "-e", "0"]
COPY --from=build /out/musiclub /musiclub
# distroless has no shell, so create the data dir here, owned by the nonroot user
COPY --from=build --chown=nonroot:nonroot /out/data /data
VOLUME /data
ENV DB_PATH=/data/club.db PORT=8080 TZ=Europe/London YTDLP_PATH=yt-dlp
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/musiclub", "healthcheck"]
ENTRYPOINT ["/musiclub"]
