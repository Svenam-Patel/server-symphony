FROM golang:alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /shop .

FROM alpine:3
RUN adduser -D -u 10001 app
COPY --from=build /shop /app/shop
USER app
ENTRYPOINT ["/app/shop"]
