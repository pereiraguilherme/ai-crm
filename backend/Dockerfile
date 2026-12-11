FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test ./... && CGO_ENABLED=0 go build -o /out/api ./cmd/api && CGO_ENABLED=0 go build -o /out/seed ./cmd/seed \
    && CGO_ENABLED=0 go build -o /out/preview-worker ./cmd/preview-worker

FROM alpine:3.23 AS runtime
WORKDIR /app
RUN apk add --no-cache ca-certificates
FROM runtime AS preview-worker
RUN apk add --no-cache ffmpeg
COPY --from=build /out/preview-worker ./
EXPOSE 8081
USER 65534
CMD ["/app/preview-worker"]

FROM runtime AS api
COPY --from=build /out/api /out/seed ./
EXPOSE 8080
USER 65534
CMD ["/app/api"]
