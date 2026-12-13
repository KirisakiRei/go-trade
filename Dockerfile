# syntax=docker/dockerfile:1

# Dockerfile engine ILA (cmd/engine).
#
# Kenapa CGO dimatikan: engine tidak butuh libc dinamis. Biner statis berjalan
# ringan di Alpine tanpa risiko selisih versi glibc antara tahap build dan jalan.
#
# Kenapa GOFLAGS=-p=1: VPS engine ber-RAM 909 MB. Kompilasi paralel Go di mesin
# sekecil itu menghabiskan memori dan OOM-killer membunuh build tanpa pesan yang
# jelas. Satu paket sekali saja jauh lebih lambat tapi selalu selesai.
#
# Berkas proto sudah di-commit di gen/, jadi protoc TIDAK dibutuhkan saat build.
# Ini disengaja: menambah toolchain lain memperbesar permukaan yang bisa gagal.

FROM golang:1.24-alpine AS build

WORKDIR /src

ENV CGO_ENABLED=0 \
    GOFLAGS=-p=1 \
    GOTOOLCHAIN=local

# go.mod/go.sum lebih dulu agar lapisan unduhan dependensi dipakai ulang saat
# hanya kode yang berubah.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

# -trimpath: jalur build tidak ikut ke biner, sehingga tidak membocorkan
# susunan folder mesin build.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/engine ./cmd/engine

FROM alpine:3.21

# ca-certificates: engine menarik candle lewat HTTPS/WSS TradingView.
# tzdata: jam pasar dan TTL sinyal bergantung pada zona waktu yang benar.
# UID/GID 1001 tetap agar cocok dengan kepemilikan volume /var/log/ila di host.
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 1001 app \
 && adduser -S -G app -u 1001 app

COPY --from=build /out/engine /app/engine

# Folder log ditulis sebagai user app; volume dari host harus bisa ditulisi.
RUN mkdir -p /var/log/ila && chown -R app:app /var/log/ila

USER app
WORKDIR /app

ENTRYPOINT ["/app/engine"]
