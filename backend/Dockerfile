# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /app
RUN apk add --no-cache git ca-certificates

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

# Runtime stage
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata wget imagemagick imagemagick-webp \
 && ([ -x /usr/bin/convert ] || ([ -x /usr/bin/magick ] && ln -s /usr/bin/magick /usr/bin/convert))
WORKDIR /app

COPY --from=builder /out/api /usr/local/bin/api
COPY --from=builder /out/migrate /usr/local/bin/migrate

RUN mkdir -p /app/data
VOLUME ["/app/data"]

EXPOSE 8080 1506

CMD ["/usr/local/bin/api"]
