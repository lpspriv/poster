# syntax=docker/dockerfile:1.7

FROM golang:1.27-alpine AS build

RUN apk add --no-cache git

WORKDIR /src
ENV GOPRIVATE=github.com/lpspriv/go-auth
ENV GIT_TERMINAL_PROMPT=0

COPY go.mod go.sum ./
RUN --mount=type=secret,id=github_token,required=true \
    token="$(cat /run/secrets/github_token)" \
    && git config --global url."https://x-access-token:${token}@github.com/".insteadOf https://github.com/ \
    && go mod download \
    && git config --global --unset-all url."https://x-access-token:${token}@github.com/".insteadOf

COPY . .
RUN mkdir -p /out \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/poster .

FROM alpine:3.22

RUN apk add --no-cache ca-certificates \
	&& addgroup -S poster \
	&& adduser -S -G poster -u 10001 poster \
	&& mkdir -p /app/POSTS \
	&& chown -R poster:poster /app

WORKDIR /app
COPY --from=build --chown=poster:poster /out/poster /app/poster

USER poster
EXPOSE 8080
ENTRYPOINT ["/app/poster"]
