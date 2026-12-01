# Two stages: build a static binary with the Go toolchain, then copy only
# that binary into a minimal image with no shell or package manager.

FROM golang:1.25-alpine AS build
WORKDIR /src

# Download modules in their own layer, so editing code does not re-download.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO_ENABLED=0 makes a static binary that needs no C library at run time.
# -trimpath drops local paths; -s -w drop debug symbols to shrink it.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bwa ./cmd/bwa

# distroless/static has CA certificates and time zone data but no shell,
# and its nonroot tag runs as an unprivileged user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/bwa /bwa
EXPOSE 8080
ENTRYPOINT ["/bwa"]
CMD ["serve", "--addr", ":8080"]
