FROM node:22-alpine AS ui
WORKDIR /u
RUN npm install -g typescript@5.6.3
COPY ui/app.ts .
RUN tsc app.ts --target es2022 --lib es2022,dom
FROM golang:1.22-alpine AS b
WORKDIR /s
COPY . .
COPY --from=ui /u/app.js ui/app.js
RUN CGO_ENABLED=0 go build -o /control
FROM alpine:3.20
COPY --from=b /control /control
ENV STATE_FILE=/data/state.json
VOLUME /data
CMD ["/control"]
