FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod *.go ./
COPY ui/ ui/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /go-seek-help .

FROM alpine:3.23
RUN addgroup -g 10001 help && adduser -D -H -u 10001 -G help help \
    && mkdir -p /data/corpus /data/history /docs \
    && chown -R 10001:10001 /data
COPY --from=build /go-seek-help /usr/local/bin/go-seek-help
USER 10001:10001
ENV DOCS_DIR=/docs CORPUS_PATH=/data/corpus/corpus.json HISTORY_DIR=/data/history
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/go-seek-help"]
CMD ["serve"]
