# Built from the project root: docker compose handles this (context: .)

# 1. Build the React dashboard
FROM node:22-alpine AS dashboard
WORKDIR /src
COPY dashboard/package.json dashboard/package-lock.json ./
RUN npm ci
COPY dashboard/ ./
RUN npm run build

# 2. Build the Go server (a single static binary)
FROM golang:alpine AS server
WORKDIR /src
COPY backend/ ./
RUN CGO_ENABLED=0 go build -o /symphony .

# 3. Small final image: just the binary and the dashboard files, running as a non-root user
FROM alpine:3
RUN adduser -D -u 10001 app
COPY --from=server /symphony /app/symphony
COPY --from=dashboard /src/dist /app/dashboard
USER app
ENV ADDR=:8080 DASHBOARD_DIR=/app/dashboard
EXPOSE 8080
ENTRYPOINT ["/app/symphony"]
