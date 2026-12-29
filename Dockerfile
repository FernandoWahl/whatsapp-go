# Build a static, CGO-free binary (modernc sqlite + whatsmeow are pure Go).
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /whatsapp-go .

# Small runtime with poppler, which reads PDFs. Runs as root so it can write the
# mounted /data volume without uid juggling (home-server, behind a proxy).
FROM alpine:3
RUN apk add --no-cache ca-certificates poppler-utils
COPY --from=build /whatsapp-go /whatsapp-go
VOLUME ["/data"]
EXPOSE 9200
ENTRYPOINT ["/whatsapp-go"]
