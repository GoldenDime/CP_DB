FROM golang:1.26.11-alpine AS builder
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN GOMAXPROCS=1 GOMEMLIMIT=320MiB CGO_ENABLED=0 go build -p 1 -trimpath -o /out/bsserver ./cmd/bsserver
FROM alpine:3.22
RUN apk --no-cache upgrade && apk add --no-cache ca-certificates tzdata
COPY --from=builder /out/bsserver /usr/local/bin/
COPY db/migrations /app/migrations
COPY db/seed/reference.sql /app/reference.sql
COPY db/seed /app/seed
COPY ops /app/ops
ENTRYPOINT ["bsserver"]
