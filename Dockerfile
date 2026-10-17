FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /command-code-proxy .

FROM alpine:latest
RUN apk --no-cache add ca-certificates
COPY --from=builder /command-code-proxy /command-code-proxy
EXPOSE 55990
ENTRYPOINT ["/command-code-proxy", "-host", "0.0.0.0"]
