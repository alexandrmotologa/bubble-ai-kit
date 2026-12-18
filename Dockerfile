FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o bubble-ai-kit ./cmd/proxy

FROM alpine:3.21
WORKDIR /app
RUN apk add --no-cache ca-certificates
COPY --from=builder /app/bubble-ai-kit /app/bubble-ai-kit
COPY --from=builder /app/public /app/public
EXPOSE 8080
ENV PORT=8080
CMD ["/app/bubble-ai-kit"]
