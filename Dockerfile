FROM golang:1.27.4 AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /webhook-relay ./cmd/api

FROM alpine:3.22
RUN adduser -D -u 10001 app
USER app
COPY --from=build /webhook-relay /webhook-relay
EXPOSE 8080
ENTRYPOINT ["/webhook-relay"]
