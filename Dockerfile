FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/gw ./cmd/gw
FROM alpine:3.22
RUN addgroup -S agent && adduser -S -G agent -u 1000 agent
COPY --from=build /out/gw /usr/local/bin/gw
USER 1000:1000
ENTRYPOINT ["gw"]
