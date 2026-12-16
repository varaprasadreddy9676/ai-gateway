FROM node:22-bookworm-slim AS web
WORKDIR /web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo.Version=${VERSION} -X github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo.Commit=${COMMIT} -X github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo.Date=${BUILD_DATE}" -o /out/gw ./cmd/gw
FROM alpine:3.22
RUN apk add --no-cache acl \
 && addgroup -S agent && adduser -S -G agent -u 1000 agent
COPY --from=build /out/gw /usr/local/bin/gw
USER 1000:1000
ENTRYPOINT ["gw"]
