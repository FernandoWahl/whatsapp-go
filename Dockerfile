# Build a static, CGO-free binary (modernc sqlite + whatsmeow are pure Go). It
# runs on the builder's own architecture and cross-compiles for the target.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# The image is distributed, so it carries the licenses of what is in it.
RUN mkdir /licenses && cd /go/pkg/mod && find . -path ./cache -prune -o -type f \( -iname 'LICENSE*' -o -iname 'COPYING*' \) -exec cp --parents {} /licenses \;
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /whatsapp-go .

# Small runtime with poppler, which reads PDFs. A new volume takes the
# owner of /data from here.
FROM alpine:3
LABEL org.opencontainers.image.source="https://github.com/FernandoWahl/whatsapp-go" \
      org.opencontainers.image.description="Your WhatsApp inside the AI: a small self-hosted MCP server" \
      org.opencontainers.image.licenses="MIT-0 AND GPL-3.0-only"
RUN apk add --no-cache ca-certificates poppler-utils && adduser -D -u 1000 app && install -d -o app -g app /data
COPY --from=build /licenses /usr/share/licenses/whatsapp-go
COPY LICENSE /usr/share/licenses/whatsapp-go/
COPY --from=build /whatsapp-go /whatsapp-go
VOLUME ["/data"]
EXPOSE 9200
USER app
ENTRYPOINT ["/whatsapp-go"]
