FROM node:24-alpine AS site
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci
COPY astro.config.mjs tsconfig.json ./
COPY public public
COPY src src
ARG SITE_URL=http://localhost:4321
ENV SITE_URL=$SITE_URL
RUN npm run build

FROM golang:1.25-alpine AS api
WORKDIR /src
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /portfolio .

FROM alpine:3.22
# vips-tools converts uploads to WebP and strips their metadata (api/media.go).
RUN apk add --no-cache vips-tools \
 && mkdir -p /data/media && chown nobody:nobody /data/media
COPY --from=api /portfolio /usr/local/bin/portfolio
COPY --from=site /src/dist /srv/site
ENV STATIC_DIR=/srv/site MEDIA_DIR=/data/media
USER nobody
EXPOSE 8080 8081
CMD ["portfolio"]
