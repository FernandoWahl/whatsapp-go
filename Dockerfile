# Build a static, CGO-free binary (modernc sqlite + whatsmeow are pure Go).
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /whatsapp-go .

# Small runtime with poppler, which reads PDFs. A new volume takes the
# owner of /data from here.
FROM alpine:3
RUN apk add --no-cache ca-certificates poppler-utils && adduser -D -u 1000 app && install -d -o app -g app /data
COPY --from=build /whatsapp-go /whatsapp-go
VOLUME ["/data"]
EXPOSE 9200
USER app
ENTRYPOINT ["/whatsapp-go"]
