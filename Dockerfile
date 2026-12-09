FROM node:24-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/index.html frontend/svelte.config.js frontend/vite.config.js ./
COPY frontend/src/ ./src/
COPY docs/show-me-the-story.webp /src/docs/
RUN npm run build

FROM golang:1.25.1-alpine AS build
WORKDIR /src
COPY go.mod main.go ./
COPY internal/ ./internal/
COPY --from=frontend /src/frontend/dist ./frontend/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/show-me-the-story .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates \
    && addgroup -g 1000 story \
    && adduser -D -H -u 1000 -G story story \
    && mkdir -p /data/storys /data/skills \
    && chown -R story:story /data
COPY --from=build /out/show-me-the-story /usr/local/bin/show-me-the-story
WORKDIR /data
USER story
EXPOSE 48090
ENTRYPOINT ["/usr/local/bin/show-me-the-story"]
