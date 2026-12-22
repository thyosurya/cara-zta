FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.mod ./
COPY internal ./internal
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -o /authorization-server ./cmd/authorization-server

FROM alpine:3.21
WORKDIR /app
COPY --from=builder /authorization-server /usr/local/bin/authorization-server
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/authorization-server"]
CMD ["-addr", ":8080", "-engine", "P1_cara", "-fallback", "0.5"]

