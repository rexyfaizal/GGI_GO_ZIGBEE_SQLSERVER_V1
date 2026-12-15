FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN go mod tidy
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/ggi-sewing ./cmd/ggi-sewing

FROM alpine:3.22
RUN addgroup -S app && adduser -S -G app app && apk add --no-cache ca-certificates tzdata
USER app
WORKDIR /app
COPY --from=builder /out/ggi-sewing /app/ggi-sewing
ENV TZ=Asia/Jakarta
EXPOSE 8087
ENTRYPOINT ["/app/ggi-sewing"]
