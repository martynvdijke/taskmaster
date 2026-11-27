# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/taskmaster .

FROM alpine:3.24
RUN apk add --no-cache ca-certificates \
    && mkdir -p /data
WORKDIR /app
COPY --from=build /out/taskmaster /app/taskmaster
ENV PORT=6270 \
    TM_DB=/data/taskmaster.db
EXPOSE 6270
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://localhost:6270/healthz || exit 1
ENTRYPOINT ["/app/taskmaster"]
