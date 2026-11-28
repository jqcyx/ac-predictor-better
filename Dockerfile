FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY userscripts/ac-predictor-better.user.js ./userscripts/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ac-predictor .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates \
    && adduser -D -u 10001 app \
    && mkdir /data && chown app:app /data
COPY --from=build /out/ac-predictor /usr/local/bin/ac-predictor
USER app
WORKDIR /data
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/ac-predictor"]
CMD ["serve", "-data", "/data", "-listen", "0.0.0.0:8080"]
